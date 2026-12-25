package compose

import (
	"slices"
	"testing"
)

func TestWarnings(t *testing.T) {
	const raw = `
version: "3.9"
name: demo
x-anything: true
networks: {front: {}}
volumes:
  plain:
  local: {driver: local}
  nfs: {driver: local, driver_opts: {type: nfs}}
  renamed: {name: other}
services:
  web:
    image: "nginx:${TAG:-latest}"
    expose: ["80"]
    x-note: ok
    restart: "no"
    depends_on: [db]
    imagee: typo
    environment:
      PASS: ${secret:PASS}
      LITERAL: $${NOT_A_VARIABLE}
    command: echo ${HOME}
    entrypoint: ["sh", "-c", "echo ${HOME}"]
    user: ${UID}
    security_opt: [seccomp:unconfined]
    deploy:
      mode: global
      restart_policy: {condition: none}
      replicas: 2
      resources:
        limits: {cpus: "1", pids: 5}
    healthcheck: {test: "true", start_interval: 1s}
  db:
    image: postgres
    restart: always
    environment: ["A=${B}"]
    runtime: nvidia
`
	want := []string{
		`service "db": "environment" uses ${...} variables, which are not substituted`,
		`service "db": "runtime" selects no supported runtime and is ignored`,
		`service "web": "depends_on" is not supported and is ignored: services start in any order`,
		`service "web": "deploy.mode" is not supported and is ignored`,
		`service "web": "deploy.resources.limits.pids" is not supported and is ignored`,
		`service "web": "deploy.restart_policy" is not supported and is ignored`,
		`service "web": "healthcheck.start_interval" is not supported and is ignored`,
		`service "web": "image" uses ${...} variables, which are not substituted`,
		`service "web": "imagee" is not a known Compose key`,
		`service "web": "restart" is treated as unless-stopped: the watchdog keeps every replica running`,
		`service "web": "security_opt" only applies no-new-privileges; other values could give the container access to the host and are ignored: "seccomp:unconfined"`,
		`service "web": "user" uses a variable, which is not substituted, and is ignored`,
		`top-level "networks" is not supported and is ignored`,
		`volume "nfs": its driver settings are ignored and a local volume is created`,
		`volume "renamed": "name" is ignored and the volume is called "renamed"`,
	}
	if got := Warnings(raw); !slices.Equal(got, want) {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}

	uk := Warnings("services:\n  app:\n    image: a\n    user: \"1\"\n", "app")
	if want := []string{`service "app": "user" is not supported for unikernel services and is ignored`}; !slices.Equal(uk, want) {
		t.Errorf("unikernel warnings = %q", uk)
	}
	if got := Warnings("services:\n  app:\n    image: a\n"); got != nil {
		t.Errorf("clean file warnings = %q", got)
	}
}

func TestWarningsForUnusableRunValues(t *testing.T) {
	const raw = `
services:
  app:
    image: a
    cpus: ${CPUS}
    dns: {a: b}
    healthcheck: {test: "curl ${URL}", interval: "${INTERVAL}"}
    deploy:
      resources: none
  ok:
    image: a
    healthcheck: {test: "curl ${URL}"}
`
	want := []string{
		`service "app": "cpus" uses a variable, which is not substituted, and is ignored`,
		`service "app": "deploy.resources" has an invalid value and is ignored`,
		`service "app": "dns" has an invalid value and is ignored`,
		`service "app": "healthcheck" uses a variable, which is not substituted, and is ignored`,
	}
	if got := Warnings(raw); !slices.Equal(got, want) {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}
