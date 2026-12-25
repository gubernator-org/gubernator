package compose

import (
	"encoding/json"
	"testing"

	"gopkg.in/yaml.v3"
)

func containerJSON(t *testing.T, service string) string {
	t.Helper()
	var o struct {
		Options `yaml:",inline"`
	}
	if err := yaml.Unmarshal([]byte(service), &o); err != nil {
		t.Fatalf("unmarshal %q: %v", service, err)
	}
	b, err := json.Marshal(o.Container())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOptionsForms(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`image: nginx`, `null`},
		{`user:`, `null`},
		{`init: false`, `null`},
		{`entrypoint: /bin/sh -c`, `{"entrypoint_line":"/bin/sh -c"}`},
		{`entrypoint: [/bin/sh, -c]`, `{"entrypoint":["/bin/sh","-c"]}`},
		{`entrypoint: ""`, `{"reset_entrypoint":true}`},
		{`entrypoint: []`, `{"reset_entrypoint":true}`},
		{`user: 1000`, `{"user":"1000"}`},
		{`user: "1000:1000"`, `{"user":"1000:1000"}`},
		{`working_dir: /srv/app`, `{"working_dir":"/srv/app"}`},
		{`hostname: db-1.local`, `{"hostname":"db-1.local"}`},
		{`cap_drop: ALL`, `{"cap_drop":["ALL"]}`},
		{`cap_drop: [NET_RAW, CAP_CHOWN]`, `{"cap_drop":["NET_RAW","CAP_CHOWN"]}`},
		{`cap_drop: [NET_RAW, NOPE]`, `{"cap_drop":["NET_RAW"]}`},
		{`security_opt: ["no-new-privileges:true", "seccomp:unconfined"]`, `{"no_new_privileges":true}`},
		{`security_opt: [no-new-privileges=true]`, `{"no_new_privileges":true}`},
		{`security_opt: ["no-new-privileges:false"]`, `null`},
		{`extra_hosts: ["a:10.0.0.1", "b=::1", "c:[fe80::1]", "d:host-gateway"]`, `{"extra_hosts":["a:10.0.0.1","b:::1","c:fe80::1","d:host-gateway"]}`},
		{`extra_hosts: {b: "::1", a: 10.0.0.1}`, `{"extra_hosts":["a:10.0.0.1","b:::1"]}`},
		{`tmpfs: /run`, `{"tmpfs":["/run"]}`},
		{`tmpfs: ["/run", "/tmp:size=64m,mode=1777"]`, `{"tmpfs":["/run","/tmp:size=64m,mode=1777"]}`},
		{`shm_size: 2gb`, `{"shm_size":"2gb"}`},
		{`shm_size: 67108864`, `{"shm_size":"67108864"}`},
		{"init: true\nread_only: \"true\"\ntty: true\nstdin_open: yes", `{"init":true,"read_only":true,"tty":true,"stdin_open":true}`},
		{`stop_signal: SIGINT`, `{"stop_signal":"SIGINT"}`},
		{`stop_grace_period: 1m30s`, `{"stop_timeout_seconds":90}`},
		{`stop_grace_period: 1500ms`, `{"stop_timeout_seconds":2}`},
		{`stop_grace_period: 0s`, `{"stop_timeout_seconds":0}`},
		{`ulimits: {nproc: 65535, nofile: {soft: 1024, hard: 2048}, memlock: -1}`, `{"ulimits":["memlock=-1:-1","nofile=1024:2048","nproc=65535:65535"]}`},
		{`sysctls: [net.core.somaxconn=1024, vm.max_map_count=262144]`, `{"sysctls":["net.core.somaxconn=1024"]}`},
		{`sysctls: {net.ipv4.tcp_syncookies: 0, kernel.sem: "250 32000"}`, `{"sysctls":["kernel.sem=250 32000","net.ipv4.tcp_syncookies=0"]}`},
		// Values that must not fail the parse nor reach Docker.
		{`user: "${UID}:${GID}"`, `null`},
		{`user: {a: b}`, `null`},
		{`working_dir: relative`, `null`},
		{`hostname: "a b"`, `null`},
		{`shm_size: lots`, `null`},
		{`init: maybe`, `null`},
		{`stop_signal: NOPE`, `null`},
		{`stop_grace_period: 30`, `null`},
		{`ulimits: {nofile: {soft: 10}, bogus: 1}`, `null`},
		{`extra_hosts: ["a", "b:not-an-ip", "--privileged:10.0.0.1 x"]`, `null`},
		{`tmpfs: [relative, /]`, `null`},
		{`entrypoint: {a: b}`, `null`},
	} {
		if got := containerJSON(t, tc.in); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
}

func TestOptionsMergeKeysAndAnchors(t *testing.T) {
	const raw = `
x-common: &common
  user: "1000"
  init: true
  privileged: true
x-caps: &caps [ALL]
services:
  web:
    <<: *common
    image: nginx
    cap_drop: *caps
`
	var doc struct {
		Services map[string]struct {
			Image   string `yaml:"image"`
			Options `yaml:",inline"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc.Services["web"].Container())
	if want := `{"user":"1000","cap_drop":["ALL"],"init":true}`; string(b) != want {
		t.Fatalf("got %s, want %s", b, want)
	}
	got := Warnings(raw)
	if len(got) != 1 || got[0] != `service "web": "privileged" is not applied, because it would give the container access to the host` {
		t.Fatalf("warnings = %q", got)
	}
}
