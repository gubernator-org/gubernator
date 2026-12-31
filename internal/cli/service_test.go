package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestParseScaleArg(t *testing.T) {
	tests := []struct {
		arg      string
		id       string
		replicas int
		wantErr  bool
	}{
		{arg: "abc=3", id: "abc", replicas: 3},
		{arg: "a=b=2", id: "a=b", replicas: 2},
		{arg: "abc", wantErr: true},
		{arg: "=3", wantErr: true},
		{arg: "abc=", wantErr: true},
		{arg: "abc=three", wantErr: true},
		{arg: "abc=3x", wantErr: true},
		{arg: "abc=1.5", wantErr: true},
		{arg: "abc=0", wantErr: true},
		{arg: "abc=-1", wantErr: true},
	}
	for _, tt := range tests {
		id, replicas, err := parseScaleArg(tt.arg)
		if (err != nil) != tt.wantErr {
			t.Errorf("parseScaleArg(%q) error = %v, wantErr %v", tt.arg, err, tt.wantErr)
			continue
		}
		if id != tt.id || replicas != tt.replicas {
			t.Errorf("parseScaleArg(%q) = %q, %d; want %q, %d", tt.arg, id, replicas, tt.id, tt.replicas)
		}
	}
}

// useTestManager points the CLI at a fake Manager through an isolated config.
func useTestManager(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GBNT_API_TOKEN", "test-token")
	saveConfig(ContextConfig{CurrentContext: "test", Contexts: []ConfigContext{{Name: "test", Server: srv.URL}}})
	if _, err := os.Stat(configPath()); err != nil {
		t.Fatalf("config not written: %v", err)
	}
}

func TestServiceScaleCommandSendsIDAndReplicas(t *testing.T) {
	var path, body string
	useTestManager(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(b)
	})

	serviceScaleCmd.Run(serviceScaleCmd, []string{"abc=3"})

	if path != "/v1/service/abc/scale" || body != `{"replicas":3}` {
		t.Errorf("sent path=%q body=%q", path, body)
	}
}

func TestScaleServiceReportsAPIError(t *testing.T) {
	useTestManager(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Service not found"}`))
	})

	err := scaleService("abc", 3)
	if err == nil || err.Error() != "API error (404): Service not found" {
		t.Errorf("scaleService error = %v", err)
	}
}
