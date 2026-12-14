package web

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/gubernator-org/gubernator/internal/auth"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/unikernel"
)

const (
	logsDefaultTail     = 200
	logsMaxTail         = 5000
	logsMaxLineBytes    = 64 << 10
	logsMaxStreams      = 32
	logsMaxUserStreams  = 6
	logsWriteWait       = 10 * time.Second
	logsPongWait        = 60 * time.Second
	logsPingPeriod      = 30 * time.Second
	logsFrameBuffer     = 32
	logsProcessWaitTime = 5 * time.Second
)

// containerNameRe guards the name before it reaches docker argv or a remote shell.
var containerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// logsStreamSem bounds the number of concurrent `docker logs -f` processes.
var logsStreamSem = make(chan struct{}, logsMaxStreams)

// logsUserStreams counts open streams per user so one account cannot take every
// slot of logsStreamSem.
var (
	logsUserMu      sync.Mutex
	logsUserStreams = map[string]int{}
)

// logsMaxDuration ends a stream after a while, so a forgotten tab does not
// outlive the session that opened it. It is a variable for tests.
var logsMaxDuration = time.Hour

// acquireLogsSlot reserves a global and a per-user stream slot. The returned
// function releases both.
func acquireLogsSlot(user string) (func(), bool) {
	select {
	case logsStreamSem <- struct{}{}:
	default:
		return nil, false
	}
	logsUserMu.Lock()
	if logsUserStreams[user] >= logsMaxUserStreams {
		logsUserMu.Unlock()
		<-logsStreamSem
		return nil, false
	}
	logsUserStreams[user]++
	logsUserMu.Unlock()
	return func() {
		logsUserMu.Lock()
		if logsUserStreams[user]--; logsUserStreams[user] <= 0 {
			delete(logsUserStreams, user)
		}
		logsUserMu.Unlock()
		<-logsStreamSem
	}, true
}

// logsCommandFactory builds the process that follows Docker container logs. It is a variable
// so tests can substitute a fake process.
var logsCommandFactory = buildLogsCommand

// unikernelLogsCommandFactory builds the process that follows Unikernel serial console logs.
var unikernelLogsCommandFactory = buildUnikernelLogsCommand

// logsUpgrader only accepts same-origin handshakes (see checkLogsStreamOrigin).
var logsUpgrader = websocket.Upgrader{
	CheckOrigin: checkLogsStreamOrigin,
}

// logFrame is the JSON message sent to the browser.
type logFrame struct {
	Stream  string `json:"stream,omitempty"`
	Line    string `json:"line,omitempty"`
	Event   string `json:"event,omitempty"`
	Message string `json:"message,omitempty"`
}

// checkLogsStreamOrigin allows requests without an Origin header (non-browser
// clients), same-origin requests, and origins listed in GBNT_WEB_ALLOWED_ORIGINS
// (comma separated, e.g. the Flutter dev server).
func checkLogsStreamOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if u, err := url.Parse(origin); err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, allowed := range strings.Split(os.Getenv("GBNT_WEB_ALLOWED_ORIGINS"), ",") {
		allowed = strings.TrimRight(strings.TrimSpace(allowed), "/")
		if allowed != "" && strings.EqualFold(allowed, origin) {
			return true
		}
	}
	slog.Warn("rejected log stream websocket origin", "origin", origin, "host", r.Host)
	return false
}

// parseLogsTail returns the requested tail clamped to 1..logsMaxTail.
func parseLogsTail(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return logsDefaultTail
	}
	if n < 1 {
		return 1
	}
	if n > logsMaxTail {
		return logsMaxTail
	}
	return n
}

// buildLogsCommand returns the docker (local) or ssh (remote worker) command
// that follows a container's logs. Arguments are passed as argv, never through
// a shell on this host; the name must already be validated.
func buildLogsCommand(ctx context.Context, node *db.Node, name string, tail int, timestamps bool) *exec.Cmd {
	args := []string{"logs", "-f", "--tail", strconv.Itoa(tail)}
	if timestamps {
		args = append(args, "--timestamps")
	}
	args = append(args, name)
	if node != nil {
		// A pty makes sshd hang up the remote docker process when ssh is killed.
		remoteCmd := "sudo docker " + strings.Join(args, " ")
		return exec.CommandContext(ctx, "ssh", getNodeSSHArgs(node.IP, true, remoteCmd)...)
	}
	return exec.CommandContext(ctx, "docker", args...)
}

// buildUnikernelLogsCommand returns the kraft/tail (local) or ssh (remote worker) command
// that follows a unikernel's serial console logs.
func buildUnikernelLogsCommand(ctx context.Context, node *db.Node, name string, tail int) *exec.Cmd {
	if node != nil {
		remoteCmd := unikernel.RemoteLogsFollowCommand(name, tail)
		return exec.CommandContext(ctx, "ssh", getNodeSSHArgs(node.IP, true, remoteCmd)...)
	}
	return unikernel.NewKraftDriver().LogsFollowCommand(ctx, name, tail)
}

// pumpLines reads r line by line and forwards each one as a frame tagged with
// stream. Lines longer than logsMaxLineBytes are truncated, invalid UTF-8 is
// replaced and carriage returns are removed. It returns when r is exhausted or
// ctx is cancelled.
func pumpLines(ctx context.Context, r io.Reader, stream string, out chan<- logFrame) {
	br := bufio.NewReaderSize(r, 64*1024)
	var line []byte
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(line) < logsMaxLineBytes {
			line = append(line, chunk...)
		}
		if err == nil && isPrefix {
			continue
		}
		if err == nil || len(line) > 0 {
			text := strings.ToValidUTF8(string(line), "�")
			text = strings.ReplaceAll(text, "\r", "")
			select {
			case out <- logFrame{Stream: stream, Line: text}:
			case <-ctx.Done():
				return
			}
		}
		line = line[:0]
		if err != nil {
			return
		}
	}
}

func taskLogsStreamHandler(c *gin.Context) {
	var task db.Task
	if err := db.DB.First(&task, "id = ?", c.Param("id")).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}
	if task.ContainerName != "" && !containerNameRe.MatchString(task.ContainerName) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid container name"})
		return
	}
	tail := parseLogsTail(c.DefaultQuery("tail", strconv.Itoa(logsDefaultTail)))
	timestamps, _ := strconv.ParseBool(c.Query("timestamps"))

	actor := "system"
	if sess := auth.ExtractUserSession(c); sess != nil {
		actor = sess.Username
	}
	release, ok := acquireLogsSlot(actor)
	if !ok {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many concurrent log streams"})
		return
	}
	defer release()

	ws, err := logsUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		slog.Warn("failed to upgrade log stream websocket", "err", err)
		return
	}
	defer func() { _ = ws.Close() }()

	isUK := task.Runtime == db.RuntimeUnikernel || unikernel.IsUnikernelInstanceName(task.ContainerName)

	if task.ContainerName == "" {
		msg := fmt.Sprintf("[Gubernator Task Diagnostics]\nStatus : %s\nNode   : %s\nWaiting for container creation...", strings.ToUpper(task.Status), task.NodeID)
		if isUK {
			msg = fmt.Sprintf("[Gubernator Task Diagnostics]\nStatus : %s\nNode   : %s\nWaiting for unikernel microVM creation...", strings.ToUpper(task.Status), task.NodeID)
		}
		if task.Error != "" {
			msg = fmt.Sprintf("[Gubernator Task Diagnostics]\nStatus : %s\nNode   : %s\nMessage: %s", strings.ToUpper(task.Status), task.NodeID, task.Error)
		}
		_ = ws.SetWriteDeadline(time.Now().Add(logsWriteWait))
		_ = ws.WriteJSON(logFrame{Stream: "system", Line: msg})
		writeLogsClose(ws)
		return
	}

	logAudit(c, actor, "LOCAL", "LOGS_STREAM", "SUCCESS", fmt.Sprintf("Live log stream opened on workload '%s' (task: %s, node: %s, runtime: %s)", task.ContainerName, task.ID, task.NodeID, task.Runtime))

	var node *db.Node
	if n, isRemote := resolveRemoteWorkerNode(task.NodeID); isRemote {
		node = n
	}
	if isUK {
		streamLogsCmd(c.Request.Context(), ws, func(ctx context.Context) *exec.Cmd {
			return unikernelLogsCommandFactory(ctx, node, task.ContainerName, tail)
		})
		return
	}
	streamLogs(c.Request.Context(), ws, node, task.ContainerName, tail, timestamps)
}

func writeLogsClose(ws *websocket.Conn) {
	_ = ws.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(logsWriteWait))
}

// streamLogs runs the Docker log process and relays its output to ws until the process
// ends or the client goes away. This goroutine is the only writer on ws.
func streamLogs(parent context.Context, ws *websocket.Conn, node *db.Node, name string, tail int, timestamps bool) {
	streamLogsCmd(parent, ws, func(ctx context.Context) *exec.Cmd {
		return logsCommandFactory(ctx, node, name, tail, timestamps)
	})
}

func streamLogsCmd(parent context.Context, ws *websocket.Conn, cmdBuilder func(context.Context) *exec.Cmd) {
	ctx, cancel := context.WithTimeout(parent, logsMaxDuration)
	defer cancel()

	sendEnd := func(f logFrame) {
		_ = ws.SetWriteDeadline(time.Now().Add(logsWriteWait))
		_ = ws.WriteJSON(f)
		writeLogsClose(ws)
	}

	cmd := cmdBuilder(ctx)
	cmd.WaitDelay = logsProcessWaitTime
	// Keep stdin open: ssh -tt would otherwise see EOF and may hang up early.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		sendEnd(logFrame{Event: "error", Message: err.Error()})
		return
	}
	defer func() { _ = stdin.Close() }()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		sendEnd(logFrame{Event: "error", Message: err.Error()})
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		sendEnd(logFrame{Event: "error", Message: err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		sendEnd(logFrame{Event: "error", Message: fmt.Sprintf("failed to start log process: %v", err)})
		return
	}

	frames := make(chan logFrame, logsFrameBuffer)
	var pumps sync.WaitGroup
	pumps.Add(2)
	go func() { defer pumps.Done(); pumpLines(ctx, stdout, "stdout", frames) }()
	go func() { defer pumps.Done(); pumpLines(ctx, stderr, "stderr", frames) }()
	pumpsDone := make(chan struct{})
	go func() { pumps.Wait(); close(pumpsDone) }()

	waited := false
	defer func() {
		// Cancelling kills the process. Wait closes our read ends once it is
		// gone, which unblocks the pumps even if a grandchild (an ssh helper)
		// still holds the write ends open.
		cancel()
		if !waited {
			_ = cmd.Wait()
		}
		<-pumpsDone
	}()

	// Reader loop: it only detects client close, pongs and errors. Any exit
	// cancels the context, which kills the process.
	ws.SetReadLimit(4096)
	_ = ws.SetReadDeadline(time.Now().Add(logsPongWait))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(logsPongWait))
	})
	go func() {
		defer cancel()
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()

	write := func(f logFrame) bool {
		_ = ws.SetWriteDeadline(time.Now().Add(logsWriteWait))
		return ws.WriteJSON(f) == nil
	}
	ticker := time.NewTicker(logsPingPeriod)
	defer ticker.Stop()

	for {
		select {
		case f := <-frames:
			if !write(f) {
				return
			}
		case <-ticker.C:
			if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(logsWriteWait)); err != nil {
				return
			}
		case <-pumpsDone:
			// Process output ended: flush what is buffered, then report the exit.
			for drained := false; !drained; {
				select {
				case f := <-frames:
					if !write(f) {
						return
					}
				default:
					drained = true
				}
			}
			waitErr := cmd.Wait()
			waited = true
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				sendEnd(logFrame{Event: "timeout", Message: "maximum stream duration reached"})
			} else if waitErr != nil && ctx.Err() == nil {
				sendEnd(logFrame{Event: "error", Message: fmt.Sprintf("log process exited: %v", waitErr)})
			} else {
				sendEnd(logFrame{Event: "eof"})
			}
			return
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				sendEnd(logFrame{Event: "timeout", Message: "maximum stream duration reached"})
			}
			return
		}
	}
}
