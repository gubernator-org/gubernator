package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

// TestLogsHelperProcess is not a real test: it is re-executed by the fake log
// process factory below. LOGS_HELPER_MODE selects "exit" (print and finish) or
// "block" (print and wait until killed).
func TestLogsHelperProcess(t *testing.T) {
	mode := os.Getenv("LOGS_HELPER_MODE")
	if mode == "" {
		return
	}
	fmt.Fprintln(os.Stdout, "hello out")
	fmt.Fprint(os.Stdout, "bad \xff byte\r\n")
	fmt.Fprintln(os.Stderr, "hello err")
	if mode == "block" {
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func fakeLogsFactory(mode string, started *[]*exec.Cmd) func(context.Context, *db.Node, string, int, bool) *exec.Cmd {
	return func(ctx context.Context, _ *db.Node, _ string, _ int, _ bool) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLogsHelperProcess$")
		cmd.Env = append(os.Environ(), "LOGS_HELPER_MODE="+mode)
		if started != nil {
			*started = append(*started, cmd)
		}
		return cmd
	}
}

// setupLogsStreamTest serves the handler and returns a channel that receives
// once per finished handler call. Receiving from it gives the test a
// happens-before edge to everything the handler did (e.g. cmd.Wait).
func setupLogsStreamTest(t *testing.T, tasks ...db.Task) (*httptest.Server, <-chan struct{}) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	var err error
	db.DB, err = gorm.Open(sqlite.Open("file:logsstream?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	sqlDB, _ := db.DB.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.DB.AutoMigrate(&db.Task{}, &db.Node{}, &db.AuditLog{}, &db.SecurityConfig{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db.DB.Exec("DELETE FROM tasks")
	for _, task := range tasks {
		if err := db.DB.Create(&task).Error; err != nil {
			t.Fatalf("seed task: %v", err)
		}
	}
	oldFactory := logsCommandFactory
	t.Cleanup(func() { logsCommandFactory = oldFactory })

	r := gin.New()
	done := make(chan struct{}, 8)
	r.GET("/api/task/:id/logs/stream", func(c *gin.Context) {
		taskLogsStreamHandler(c)
		done <- struct{}{}
	})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv, done
}

func wsURL(srv *httptest.Server, id, query string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/task/" + id + "/logs/stream" + query
}

func waitStreamsReleased(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(logsStreamSem) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("log stream was not released after the client left")
}

func TestContainerNameValidation(t *testing.T) {
	valid := []string{"web-1", "gbnt_stack.web_1", "a", "Web.v2-3"}
	invalid := []string{"", "-rm", "_x", ".x", "a b", "a;rm -rf /", "a$(id)", "a`id`", "a\nb", "a/b"}
	for _, n := range valid {
		if !containerNameRe.MatchString(n) {
			t.Errorf("expected %q to be valid", n)
		}
	}
	for _, n := range invalid {
		if containerNameRe.MatchString(n) {
			t.Errorf("expected %q to be rejected", n)
		}
	}
}

func TestParseLogsTail(t *testing.T) {
	cases := map[string]int{
		"":      logsDefaultTail,
		"abc":   logsDefaultTail,
		"0":     1,
		"-5":    1,
		"1":     1,
		"300":   300,
		"5000":  5000,
		"99999": logsMaxTail,
	}
	for in, want := range cases {
		if got := parseLogsTail(in); got != want {
			t.Errorf("parseLogsTail(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestBuildLogsCommandLocal(t *testing.T) {
	cmd := buildLogsCommand(context.Background(), nil, "web-1", 50, true)
	got := strings.Join(cmd.Args, " ")
	want := "docker logs -f --tail 50 --timestamps web-1"
	if got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}
}

func TestCheckLogsStreamOrigin(t *testing.T) {
	t.Setenv("GBNT_WEB_ALLOWED_ORIGINS", " http://localhost:50123 , https://dev.example.com/ ")
	cases := []struct {
		name, origin, host string
		want               bool
	}{
		{"no origin", "", "gbnt:4001", true},
		{"same origin", "http://gbnt:4001", "gbnt:4001", true},
		{"same origin case", "http://GBNT:4001", "gbnt:4001", true},
		{"other port", "http://gbnt:5601", "gbnt:4001", false},
		{"other host", "http://evil.example", "gbnt:4001", false},
		{"allowlisted", "http://localhost:50123", "gbnt:4001", true},
		{"allowlisted trailing slash", "https://dev.example.com", "gbnt:4001", true},
		{"not allowlisted", "http://localhost:50124", "gbnt:4001", false},
		{"garbage origin", "null", "gbnt:4001", false},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := checkLogsStreamOrigin(r); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLogsStreamTaskNotFound(t *testing.T) {
	srv, _ := setupLogsStreamTest(t)
	resp, err := http.Get(srv.URL + "/api/task/missing/logs/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

func TestLogsStreamInvalidContainerName(t *testing.T) {
	srv, _ := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "node-local-manager", Status: "running", ContainerName: "x; rm -rf /"})
	resp, err := http.Get(srv.URL + "/api/task/t1/logs/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

func TestLogsStreamRejectsForeignOrigin(t *testing.T) {
	srv, _ := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "node-local-manager", Status: "running", ContainerName: "web-1"})
	hdr := http.Header{"Origin": []string{"http://evil.example"}}
	_, resp, err := websocket.DefaultDialer.Dial(wsURL(srv, "t1", ""), hdr)
	if err == nil {
		t.Fatal("expected handshake to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("response = %v, want 403", resp)
	}
	waitStreamsReleased(t)
}

func TestLogsStreamWithoutContainerSendsDiagnostics(t *testing.T) {
	srv, done := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "n1", Status: "pending"})
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "t1", ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var f logFrame
	if err := conn.ReadJSON(&f); err != nil {
		t.Fatal(err)
	}
	if f.Stream != "system" || !strings.Contains(f.Line, "PENDING") {
		t.Fatalf("unexpected frame: %+v", f)
	}
	_ = conn.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("handler did not return after client close")
	}
}

func TestLogsStreamEndToEnd(t *testing.T) {
	srv, _ := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "node-local-manager", Status: "running", ContainerName: "web-1"})
	logsCommandFactory = fakeLogsFactory("exit", nil)

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "t1", "?tail=10"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	lines := map[string][]string{}
	var last logFrame
	for {
		var f logFrame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatalf("read: %v (frames so far: %v)", err, lines)
		}
		if f.Event != "" {
			last = f
			break
		}
		lines[f.Stream] = append(lines[f.Stream], f.Line)
	}
	if last.Event != "eof" {
		t.Fatalf("final event = %+v, want eof", last)
	}
	if len(lines["stdout"]) != 2 || lines["stdout"][0] != "hello out" {
		t.Fatalf("stdout = %q", lines["stdout"])
	}
	if lines["stdout"][1] != "bad � byte" {
		t.Fatalf("invalid UTF-8 / CR not sanitized: %q", lines["stdout"][1])
	}
	if len(lines["stderr"]) != 1 || lines["stderr"][0] != "hello err" {
		t.Fatalf("stderr = %q", lines["stderr"])
	}
	waitStreamsReleased(t)
}

func TestLogsStreamKillsProcessOnClientClose(t *testing.T) {
	srv, done := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "node-local-manager", Status: "running", ContainerName: "web-1"})
	var started []*exec.Cmd
	logsCommandFactory = fakeLogsFactory("block", &started)

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "t1", ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	var f logFrame
	if err := conn.ReadJSON(&f); err != nil {
		t.Fatalf("expected a streamed line: %v", err)
	}
	if f.Line != "hello out" && f.Line != "hello err" {
		t.Fatalf("unexpected first line %+v", f)
	}

	// The fake process sleeps for a minute: it can only be gone because the
	// handler killed it after the client closed the socket.
	_ = conn.Close()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("process was not terminated promptly")
	}
	if len(started) != 1 || started[0].ProcessState == nil {
		t.Fatal("log process was not waited for")
	}
	if started[0].ProcessState.Success() {
		t.Fatal("process should have been killed, not exited cleanly")
	}
}

func TestLogsStreamTooManyStreams(t *testing.T) {
	srv, _ := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "node-local-manager", Status: "running", ContainerName: "web-1"})
	for i := 0; i < logsMaxStreams; i++ {
		logsStreamSem <- struct{}{}
	}
	defer func() {
		for len(logsStreamSem) > 0 {
			<-logsStreamSem
		}
	}()
	resp, err := http.Get(srv.URL + "/api/task/t1/logs/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
}

func TestAcquireLogsSlotPerUser(t *testing.T) {
	var releases []func()
	for i := 0; i < logsMaxUserStreams; i++ {
		rel, ok := acquireLogsSlot("alice")
		if !ok {
			t.Fatalf("slot %d refused", i)
		}
		releases = append(releases, rel)
	}
	if _, ok := acquireLogsSlot("alice"); ok {
		t.Fatal("per-user cap not enforced")
	}
	if len(logsStreamSem) != logsMaxUserStreams {
		t.Fatalf("refused request leaked a global slot: %d", len(logsStreamSem))
	}
	rel, ok := acquireLogsSlot("bob")
	if !ok {
		t.Fatal("other users must not be affected")
	}
	rel()
	releases[0]()
	rel, ok = acquireLogsSlot("alice")
	if !ok {
		t.Fatal("slot not reusable after release")
	}
	rel()
	for _, r := range releases[1:] {
		r()
	}
	if len(logsStreamSem) != 0 || len(logsUserStreams) != 0 {
		t.Fatalf("slots leaked: sem=%d users=%v", len(logsStreamSem), logsUserStreams)
	}
}

func TestLogsStreamMaxDuration(t *testing.T) {
	srv, done := setupLogsStreamTest(t, db.Task{ID: "t1", ServiceID: "s", NodeID: "node-local-manager", Status: "running", ContainerName: "web-1"})
	logsCommandFactory = fakeLogsFactory("block", nil)
	old := logsMaxDuration
	logsMaxDuration = 500 * time.Millisecond
	t.Cleanup(func() { logsMaxDuration = old })

	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv, "t1", ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	for {
		var f logFrame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatalf("read: %v", err)
		}
		if f.Event != "" {
			if f.Event != "timeout" {
				t.Fatalf("event = %+v, want timeout", f)
			}
			break
		}
	}
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("handler did not finish")
	}
}

func TestBuildLogsCommandRemote(t *testing.T) {
	cmd := buildLogsCommand(context.Background(), &db.Node{IP: "10.0.0.5"}, "web-1", 25, true)
	if !strings.HasPrefix(filepath.Base(cmd.Args[0]), "ssh") {
		t.Fatalf("command = %q, want ssh", cmd.Args[0])
	}
	if !slices.Contains(cmd.Args, "-tt") {
		t.Fatalf("missing -tt in %v", cmd.Args)
	}
	last := cmd.Args[len(cmd.Args)-1]
	if want := "sudo docker logs -f --tail 25 --timestamps web-1"; last != want {
		t.Fatalf("remote command = %q, want %q", last, want)
	}
}

func TestBuildUnikernelLogsCommandRemote(t *testing.T) {
	cmd := buildUnikernelLogsCommand(context.Background(), &db.Node{IP: "10.0.0.6"}, "gbnt-uk-task-1", 50)
	if !strings.HasPrefix(filepath.Base(cmd.Args[0]), "ssh") {
		t.Fatalf("command = %q, want ssh", cmd.Args[0])
	}
	if !slices.Contains(cmd.Args, "-tt") {
		t.Fatalf("missing -tt in %v", cmd.Args)
	}
	last := cmd.Args[len(cmd.Args)-1]
	if !strings.Contains(last, "logs -f 'gbnt-uk-task-1'") || !strings.Contains(last, "console.log") {
		t.Fatalf("unexpected remote unikernel logs command: %q", last)
	}
}

func TestTaskLogsStreamUnikernelRouting(t *testing.T) {
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	task := db.Task{
		ID:            "uk-stream-1",
		ServiceID:     "svc-uk-1",
		NodeID:        "node-local-manager",
		Runtime:       db.RuntimeUnikernel,
		Status:        "running",
		ContainerName: "gbnt-uk-uk-stream-1",
	}
	if err := db.DB.Create(&task).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}

	origUK := unikernelLogsCommandFactory
	t.Cleanup(func() { unikernelLogsCommandFactory = origUK })
	var routed bool
	unikernelLogsCommandFactory = func(ctx context.Context, node *db.Node, name string, tail int) *exec.Cmd {
		routed = name == "gbnt-uk-uk-stream-1"
		return exec.CommandContext(ctx, "sh", "-c", "printf 'unikraft serial boot ok\\n'")
	}

	r := gin.New()
	r.GET("/api/task/:id/logs/stream", taskLogsStreamHandler)
	srv := httptest.NewServer(r)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/task/uk-stream-1/logs/stream"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	var gotLine bool
	for {
		var f logFrame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatalf("read: %v", err)
		}
		if f.Line == "unikraft serial boot ok" {
			gotLine = true
		}
		if f.Event == "eof" {
			break
		}
		if f.Event == "error" {
			t.Fatalf("unexpected error event: %+v", f)
		}
	}
	if !routed || !gotLine {
		t.Fatalf("expected unikernel logs route (routed=%v, gotLine=%v)", routed, gotLine)
	}
}

func TestPumpLines(t *testing.T) {
	long := strings.Repeat("a", 40*1024)
	huge := strings.Repeat("b", logsMaxLineBytes+4096)
	cases := []struct {
		name, in string
		want     []string
		wantLen  int // when set, only the length of the first line is checked
	}{
		{name: "plain", in: "one\ntwo\n", want: []string{"one", "two"}},
		{name: "no trailing newline", in: "tail", want: []string{"tail"}},
		{name: "crlf", in: "a\r\nb\r\n", want: []string{"a", "b"}},
		{name: "embedded cr", in: "50%\r100%\n", want: []string{"50%100%"}},
		{name: "invalid utf8", in: "x\xffy\n", want: []string{"x\ufffdy"}},
		{name: "long line", in: long + "\n", want: []string{long}},
		{name: "truncated line", in: huge + "\nnext\n", wantLen: logsMaxLineBytes},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := make(chan logFrame, 16)
			pumpLines(context.Background(), strings.NewReader(tc.in), "stderr", out)
			close(out)
			var got []string
			for f := range out {
				if f.Stream != "stderr" {
					t.Fatalf("stream = %q, want stderr", f.Stream)
				}
				got = append(got, f.Line)
			}
			if tc.wantLen > 0 {
				if len(got) != 2 || len(got[0]) != tc.wantLen || got[1] != "next" {
					t.Fatalf("unexpected result: %d lines", len(got))
				}
				return
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %d lines, want %d", len(got), len(tc.want))
			}
		})
	}
}
