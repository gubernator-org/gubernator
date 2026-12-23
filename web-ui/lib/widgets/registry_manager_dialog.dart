import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';
import 'image_pull_dialog.dart';

/// Manages Docker Hub, Local/Private Registry credentials (AES-256-GCM encrypted),
/// login tests, cluster-wide Centurion auth sync, Registry v2 catalog browsing,
/// and 1-click local `registry:2` deployment behind Caddy.
class RegistryManagerDialog extends StatefulWidget {
  final List<Node> nodes;
  final VoidCallback onChanged;

  const RegistryManagerDialog({
    super.key,
    required this.nodes,
    required this.onChanged,
  });

  @override
  State<RegistryManagerDialog> createState() => _RegistryManagerDialogState();
}

class _RegistryManagerDialogState extends State<RegistryManagerDialog> {
  List<RegistryCredentialModel> _registries = [];
  bool _loading = true;
  bool _acting = false;
  String? _statusMsg;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() => _loading = true);
    final list = await ApiService.fetchRegistries();
    if (mounted) {
      setState(() {
        _registries = list;
        _loading = false;
      });
    }
  }

  Future<void> _deployLocalRegistry() async {
    final domainCtrl = TextEditingController(text: 'registry.gbnt.local');
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Deploy Local Registry (registry:2)'),
        content: SizedBox(
          width: 420,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text(
                'Deploys a persistent private Docker Registry stored in /var/contenedores/gbnt-registry '
                'behind Caddy with automatic internal TLS and registers it as "registry-local".',
                style: TextStyle(fontSize: 12),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: domainCtrl,
                decoration: const InputDecoration(labelText: 'Caddy Domain', isDense: true),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Deploy Registry')),
        ],
      ),
    );
    if (confirmed != true) {
      domainCtrl.dispose();
      return;
    }

    setState(() {
      _acting = true;
      _statusMsg = 'Deploying local registry:2 stack...';
    });
    final res = await ApiService.deployLocalRegistry(domain: domainCtrl.text.trim());
    domainCtrl.dispose();
    if (!mounted) return;
    setState(() {
      _acting = false;
      _statusMsg = res['message']?.toString() ?? res['error']?.toString();
    });
    await _load();
    widget.onChanged();
  }

  Future<void> _showAddDialog() async {
    final nameCtrl = TextEditingController();
    final urlCtrl = TextEditingController(text: 'docker.io');
    final userCtrl = TextEditingController();
    final secretCtrl = TextEditingController();
    String provider = 'dockerhub';
    bool insecure = false;
    bool isDefault = false;
    bool saving = false;
    String? errMsg;

    await showDialog(
      context: context,
      builder: (dCtx) => StatefulBuilder(
        builder: (dCtx, setDState) => AlertDialog(
          title: const Text('Add Docker Registry / Credential'),
          content: SizedBox(
            width: 480,
            child: SingleChildScrollView(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  DropdownButtonFormField<String>(
                    initialValue: provider,
                    decoration: const InputDecoration(labelText: 'Provider Preset', isDense: true),
                    items: const [
                      DropdownMenuItem(value: 'dockerhub', child: Text('Docker Hub (docker.io)')),
                      DropdownMenuItem(value: 'local', child: Text('Local / Private Registry v2')),
                      DropdownMenuItem(value: 'ghcr', child: Text('GitHub Container Registry (ghcr.io)')),
                      DropdownMenuItem(value: 'harbor', child: Text('Harbor Enterprise Registry')),
                      DropdownMenuItem(value: 'gitlab', child: Text('GitLab Container Registry')),
                      DropdownMenuItem(value: 'custom', child: Text('Custom Registry')),
                    ],
                    onChanged: (v) {
                      if (v == null) return;
                      setDState(() {
                        provider = v;
                        if (v == 'dockerhub') {
                          urlCtrl.text = 'docker.io';
                          insecure = false;
                        } else if (v == 'ghcr') {
                          urlCtrl.text = 'ghcr.io';
                          insecure = false;
                        } else if (v == 'gitlab') {
                          urlCtrl.text = 'registry.gitlab.com';
                          insecure = false;
                        } else if (v == 'local') {
                          urlCtrl.text = 'registry.gbnt.local';
                          insecure = true;
                        }
                      });
                    },
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: nameCtrl,
                    decoration: const InputDecoration(labelText: 'Alias Name', hintText: 'dockerhub-corp', isDense: true),
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: urlCtrl,
                    decoration: const InputDecoration(labelText: 'Registry URL', hintText: 'registry.gbnt.local:5000', isDense: true),
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: userCtrl,
                    decoration: const InputDecoration(labelText: 'Username (optional for anonymous local)', isDense: true),
                  ),
                  const SizedBox(height: 10),
                  TextField(
                    controller: secretCtrl,
                    obscureText: true,
                    decoration: const InputDecoration(labelText: 'Password / Access Token (encrypted AES-256-GCM)', isDense: true),
                  ),
                  const SizedBox(height: 6),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    dense: true,
                    title: const Text('Allow HTTP / Self-Signed TLS', style: TextStyle(fontSize: 12)),
                    value: insecure,
                    onChanged: (v) => setDState(() => insecure = v),
                  ),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    dense: true,
                    title: const Text('Set as Default Push Registry', style: TextStyle(fontSize: 12)),
                    value: isDefault,
                    onChanged: (v) => setDState(() => isDefault = v),
                  ),
                  if (errMsg != null) ...[
                    const SizedBox(height: 8),
                    Text(errMsg!, style: const TextStyle(color: Colors.redAccent, fontSize: 12)),
                  ],
                ],
              ),
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(dCtx), child: const Text('Cancel')),
            FilledButton.icon(
              icon: saving
                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                  : const Icon(Icons.lock, size: 15),
              label: const Text('Save Encrypted'),
              onPressed: saving
                  ? null
                  : () async {
                      setDState(() {
                        saving = true;
                        errMsg = null;
                      });
                      final res = await ApiService.createRegistry(
                        name: nameCtrl.text.trim(),
                        registryUrl: urlCtrl.text.trim(),
                        provider: provider,
                        username: userCtrl.text.trim(),
                        secret: secretCtrl.text.trim(),
                        insecureHttp: insecure,
                        isDefault: isDefault,
                      );
                      final code = res['_statusCode'] as int? ?? 500;
                      if (code == 201 || code == 200) {
                        if (dCtx.mounted) Navigator.pop(dCtx);
                        await _load();
                      } else {
                        setDState(() {
                          saving = false;
                          errMsg = res['error']?.toString() ?? 'Failed ($code)';
                        });
                      }
                    },
            ),
          ],
        ),
      ),
    );
    nameCtrl.dispose();
    urlCtrl.dispose();
    userCtrl.dispose();
    secretCtrl.dispose();
  }

  Future<void> _test(RegistryCredentialModel reg) async {
    setState(() {
      _acting = true;
      _statusMsg = 'Testing ${reg.name}...';
    });
    final res = await ApiService.testRegistry(reg.id);
    if (!mounted) return;
    setState(() {
      _acting = false;
      _statusMsg = res['ok'] == true
          ? '✓ ${reg.name}: ${res['message']} (${res['latency_ms']}ms)'
          : '✗ ${reg.name}: ${res['message']}';
    });
  }

  Future<void> _syncCluster(RegistryCredentialModel reg) async {
    setState(() {
      _acting = true;
      _statusMsg = 'Syncing ${reg.name} login to all Centurions...';
    });
    final res = await ApiService.syncRegistryToCluster(reg.id);
    if (!mounted) return;
    setState(() {
      _acting = false;
      _statusMsg = 'Synced ${reg.name}: ${res['nodes'] ?? res['error']}';
    });
  }

  void _openPullFromRegistry(RegistryCredentialModel reg) {
    showDialog(
      context: context,
      builder: (_) => ImagePullDialog(
        nodes: widget.nodes,
        initialRegistryId: reg.id,
        onSuccess: widget.onChanged,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return Dialog(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 820, maxHeight: 620),
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(20, 16, 12, 12),
              child: Row(
                children: [
                  const Icon(Icons.dns_outlined, color: Color(0xFF38BDF8)),
                  const SizedBox(width: 10),
                  const Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('Docker Registries & Credentials Vault', style: TextStyle(fontSize: 16, fontWeight: FontWeight.bold)),
                        Text('Docker Hub, Local Registry v2, GHCR, Harbor & GitLab (AES-256-GCM)', style: TextStyle(fontSize: 11, color: Colors.grey)),
                      ],
                    ),
                  ),
                  OutlinedButton.icon(
                    icon: const Icon(Icons.rocket_launch_outlined, size: 15),
                    label: const Text('Deploy Local Registry'),
                    onPressed: _acting ? null : _deployLocalRegistry,
                  ),
                  const SizedBox(width: 8),
                  FilledButton.icon(
                    icon: const Icon(Icons.add, size: 16),
                    label: const Text('Add Registry'),
                    onPressed: _acting ? null : _showAddDialog,
                  ),
                  const SizedBox(width: 4),
                  IconButton(icon: const Icon(Icons.close), onPressed: () => Navigator.pop(context)),
                ],
              ),
            ),
            if (_statusMsg != null)
              Container(
                width: double.infinity,
                padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 8),
                color: (_statusMsg!.startsWith('✗') ? Colors.redAccent : const Color(0xFF10B981)).withValues(alpha: 0.14),
                child: Text(_statusMsg!, style: const TextStyle(fontSize: 12)),
              ),
            const Divider(height: 1),
            Expanded(
              child: _loading
                  ? const Center(child: CircularProgressIndicator())
                  : _registries.isEmpty
                      ? const Center(
                          child: Text('No registries configured. Add Docker Hub credentials or deploy a Local Registry v2.'),
                        )
                      : ListView.separated(
                          padding: const EdgeInsets.all(14),
                          itemCount: _registries.length,
                          separatorBuilder: (_, _) => const SizedBox(height: 8),
                          itemBuilder: (_, i) {
                            final reg = _registries[i];
                            return Card(
                              elevation: 0,
                              shape: RoundedRectangleBorder(
                                borderRadius: BorderRadius.circular(10),
                                side: BorderSide(color: Theme.of(context).dividerColor),
                              ),
                              child: ListTile(
                                leading: CircleAvatar(
                                  backgroundColor: const Color(0xFF38BDF8).withValues(alpha: 0.15),
                                  child: Icon(
                                    reg.provider == 'local' ? Icons.storage : Icons.public,
                                    color: const Color(0xFF38BDF8),
                                    size: 20,
                                  ),
                                ),
                                title: Row(
                                  children: [
                                    Text(reg.name, style: const TextStyle(fontWeight: FontWeight.bold)),
                                    const SizedBox(width: 8),
                                    Text(reg.provider.toUpperCase(), style: const TextStyle(fontSize: 10, color: Colors.grey)),
                                    if (reg.isDefault) ...[
                                      const SizedBox(width: 6),
                                      const Text('DEFAULT', style: TextStyle(fontSize: 10, fontWeight: FontWeight.bold, color: Color(0xFF10B981))),
                                    ],
                                    if (reg.insecureHttp) ...[
                                      const SizedBox(width: 6),
                                      const Text('HTTP/INSECURE', style: TextStyle(fontSize: 10, color: Colors.amber)),
                                    ],
                                  ],
                                ),
                                subtitle: Text(
                                  '${reg.registryUrl}  •  User: ${reg.username.isEmpty ? "(anon)" : reg.username}  •  ${reg.secretHint}',
                                  style: const TextStyle(fontSize: 11),
                                ),
                                trailing: Row(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    IconButton(
                                      tooltip: 'Test Connection / Login',
                                      icon: const Icon(Icons.network_check, size: 18, color: Color(0xFF10B981)),
                                      onPressed: _acting ? null : () => _test(reg),
                                    ),
                                    IconButton(
                                      tooltip: 'Browse Catalog / Pull',
                                      icon: const Icon(Icons.cloud_download_outlined, size: 18, color: Color(0xFF38BDF8)),
                                      onPressed: _acting ? null : () => _openPullFromRegistry(reg),
                                    ),
                                    IconButton(
                                      tooltip: 'Sync docker login to all Centurions',
                                      icon: const Icon(Icons.sync, size: 18, color: Color(0xFF8B5CF6)),
                                      onPressed: _acting ? null : () => _syncCluster(reg),
                                    ),
                                    IconButton(
                                      tooltip: 'Delete',
                                      icon: const Icon(Icons.delete_outline, size: 18, color: Colors.redAccent),
                                      onPressed: _acting
                                          ? null
                                          : () async {
                                              await ApiService.deleteRegistry(reg.id);
                                              await _load();
                                            },
                                    ),
                                  ],
                                ),
                              ),
                            );
                          },
                        ),
            ),
          ],
        ),
      ),
    );
  }
}
