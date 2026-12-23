# Rule: Post-Task Deployment to Multipass Cluster (`gbnt-manager` + `gbnt-worker1`)

Whenever an AI agent finishes implementing a feature, bug fix, or release in Gubernator, after building the Flutter Web bundle (`make flutter`), bumping `VERSION`, and passing Go tests, the agent MUST deploy the updated binary **in-place** to the user's two live Multipass VMs (without deleting or recreating the VMs or their data):

- **`gbnt-manager`** (`linux/arm64`, systemd unit: `gbnt-manager.service`, binary at `/home/ubuntu/gbnt` and `/usr/local/bin/gbnt`)
- **`gbnt-worker1`** (`linux/arm64`, systemd unit: `gbnt-worker.service`, binary at `/home/ubuntu/gbnt` and `/usr/local/bin/gbnt`)

## Deployment Procedure
1. Cross-compile for `linux/arm64` (embedding the fresh `internal/web/flutter/` assets):
   ```bash
   mkdir -p bin && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags "-X main.version=$(cat VERSION)" -o bin/gbnt-linux-arm64 ./cmd/gbnt
   ```
2. Transfer and restart in-place on both nodes:
   ```bash
   multipass transfer bin/gbnt-linux-arm64 gbnt-manager:/tmp/gbnt-new
   multipass transfer bin/gbnt-linux-arm64 gbnt-worker1:/tmp/gbnt-new
   multipass exec gbnt-manager -- sudo bash -c 'systemctl stop gbnt-manager && install -o ubuntu -g ubuntu -m 0755 /tmp/gbnt-new /home/ubuntu/gbnt && install -o root -g root -m 0755 /tmp/gbnt-new /usr/local/bin/gbnt && rm -f /tmp/gbnt-new && systemctl start gbnt-manager'
   multipass exec gbnt-worker1 -- sudo bash -c 'systemctl stop gbnt-worker && install -o ubuntu -g ubuntu -m 0755 /tmp/gbnt-new /home/ubuntu/gbnt && install -o ubuntu -g ubuntu -m 0755 /tmp/gbnt-new /usr/local/bin/gbnt && rm -f /tmp/gbnt-new && systemctl start gbnt-worker'
   ```
3. Verify health on both VMs:
   - Confirm `systemctl is-active gbnt-manager` and `systemctl is-active gbnt-worker` return `active`.
   - Confirm `/usr/local/bin/gbnt version` matches `VERSION`.
   - Confirm API (`:4000/v1/node/ls` with the cluster Bearer token) lists both nodes active and Web UI (`:4001/`) returns HTTP 200.
