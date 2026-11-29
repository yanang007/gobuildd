package remote_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
)

func TestExecuteUsesActionAndReplaysDiagnostics(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/exec/execute" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		var req struct {
			Action   struct{ Command struct{ Arguments []string } }
			Deadline time.Time
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Action.Command.Arguments) != 1 || req.Action.Command.Arguments[0] != "plain.go" {
			t.Errorf("action = %+v, err = %v", req, err)
		}
		if !req.Deadline.Equal(deadline) {
			t.Errorf("execute deadline = %v, want %v", req.Deadline, deadline)
		}
		w.Write([]byte(`{"status":"compile_error","fallback":false,"exitCode":2,"stdout":"YWRpbmc=","stderr":"YmFkCg=="}`))
	}))
	defer srv.Close()
	client := remote.New(srv.URL, srv.Client())
	res, err := client.Execute(ctx, executor.Action{Command: executor.Command{Arguments: []string{"plain.go"}}})
	if err != nil || res.Status != executor.CompileError || res.Fallback || res.ExitCode != 2 || string(res.Stdout) != "ading" || string(res.Stderr) != "bad\n" {
		t.Fatalf("result %+v, err %v", res, err)
	}
}
