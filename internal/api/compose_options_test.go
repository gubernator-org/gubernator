package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/db"
)

// workerRunCommand returns the shell line the manager would send to a worker to
// start the service, without running SSH.
func workerRunCommand(t *testing.T, svc db.Service) string {
	t.Helper()
	var command string
	old := runSSHCommand
	runSSHCommand = func(cmd *exec.Cmd) error {
		if last := cmd.Args[len(cmd.Args)-1]; strings.Contains(last, "docker run") {
			command = last
			return errors.New("stop here")
		}
		return nil
	}
	defer func() { runSSHCommand = old }()
	executeRemoteWorkerTask(db.Task{ID: "0123456789ab", ServiceID: svc.ID}, svc, db.Node{ID: "w1", IP: "10.0.0.1", Role: "worker"})
	return command
}

func TestWorkerRunCommandWithoutOptionsIsUnchanged(t *testing.T) {
	initReconcilerTestDB(t)
	got := workerRunCommand(t, db.Service{ID: "s", Name: "web", Image: "nginx:alpine", Command: "nginx -g 'daemon off;'"})
	want := "sudo docker rm -f 'gbnt-0123456789ab' 2>/dev/null || true && sudo docker run -d --restart unless-stopped --network 'gbnt-net' --name 'gbnt-0123456789ab' -l 'gbnt.task.id=0123456789ab' " +
		"--network-alias 'web' --network-alias 'web.gbnt' --network-alias 'web.gbnt.local' " +
		"-e 'GBNT_NODE_ID=w1' -e 'GBNT_NODE_IP=10.0.0.1' -e 'GBNT_NODE_ROLE=worker' -e 'GBNT_TASK_ID=0123456789ab' -e 'GBNT_SERVICE_NAME=web' " +
		"--dns '8.8.8.8' --dns-search 'gbnt.local' 'nginx:alpine' 'nginx' '-g' 'daemon off;'"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWorkerRunCommandQuotesOptions(t *testing.T) {
	initReconcilerTestDB(t)
	evil := `x'; touch /tmp/pwned; echo '$(id) --privileged`
	svc := db.Service{ID: "s", Name: "web", Image: "img", Command: "serve", CpuLimit: evil, MemoryLimit: evil, MemoryReservation: evil, Options: &db.ContainerOptions{
		Entrypoint: []string{evil, evil},
		Sysctls:    []string{"net.x=" + evil},
		Tmpfs:      []string{"/" + evil},
	}}
	got := workerRunCommand(t, svc)
	_, run, ok := strings.Cut(got, "&& sudo docker run ")
	if !ok {
		t.Fatalf("no run command in %q", got)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	// Let a shell split the line: printf receives exactly what docker would.
	out, err := exec.Command(sh, "-c", `printf '%s\n' `+run).Output()
	if err != nil {
		t.Fatalf("shell: %v (%s)", err, run)
	}
	argv := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	for _, flag := range []string{"--cpus", "--memory", "--memory-reservation"} {
		if i := slices.Index(argv, flag); i < 0 || argv[i+1] != evil {
			t.Fatalf("%s is not passed literally: %q", flag, argv)
		}
	}
	tail := argv[len(argv)-6:]
	want := []string{"--entrypoint=" + evil, "--tmpfs=/" + evil, "--sysctl=net.x=" + evil, "img", evil, "serve"}
	if !reflect.DeepEqual(tail, want) {
		t.Fatalf("got %q\nwant %q", tail, want)
	}
}

func TestNodeTasksCarryOptions(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w1")
	opts := &db.ContainerOptions{User: "1000", Init: true}
	db.DB.Create(&db.Service{ID: "s", StackID: "st", Name: "web", Image: "img", Options: opts})
	db.DB.Create(&db.Task{ID: "t1", ServiceID: "s", NodeID: "w1", Status: "pending"})

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/node/tasks/w1", nil)
	c.Params = gin.Params{{Key: "node_id", Value: "w1"}}
	NodeTasksHandler(c)

	var resp TaskResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Tasks) != 1 || !reflect.DeepEqual(resp.Tasks[0].Options, opts) {
		t.Fatalf("tasks = %s", rec.Body.String())
	}
}

func TestStackSaveReturnsWarnings(t *testing.T) {
	initReconcilerTestDB(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	gin.SetMode(gin.TestMode)
	body, _ := json.Marshal(StackDeployRequest{Name: "warn", ComposeRaw: "services:\n  web:\n    image: nginx\n    user: \"1000\"\n    depends_on: [db]\n"})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/stack/save", strings.NewReader(string(body)))
	StackSaveHandler(c)

	var resp struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Warnings) != 1 || !strings.Contains(resp.Warnings[0], `"depends_on"`) {
		t.Fatalf("response = %s", rec.Body.String())
	}
	var svc db.Service
	if err := db.DB.First(&svc, "name = ?", "web").Error; err != nil || svc.Options == nil || svc.Options.User != "1000" {
		t.Fatalf("saved service options = %+v (%v)", svc.Options, err)
	}
}
