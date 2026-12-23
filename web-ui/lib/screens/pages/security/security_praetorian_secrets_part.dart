part of '../security_page.dart';

extension _SecurityPraetorianSecretsExt on _SecurityPageState {
  Widget _buildPraetorianSecretsTab(bool isDark, Color primaryColor) {
    final m = widget.state.modules;
    final running = _vaultStatus?['running'] == true || m.vaultRunning;
    final healthy = _vaultStatus?['healthy'] == true;
    final dns = _vaultStatus?['dns']?.toString() ?? m.vaultDns;
    final ingressUrl = _vaultStatus?['ingress_url']?.toString() ?? m.vaultUrl;
    final version = _vaultStatus?['version']?.toString() ?? '';
    final latencyMs = _vaultStatus?['latency_ms'];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // OpenBao Status Banner
        Container(
          padding: const EdgeInsets.all(14),
          decoration: BoxDecoration(
            color: isDark ? const Color(0xFF141A18) : const Color(0xFFF0FDF4),
            borderRadius: BorderRadius.circular(10),
            border: Border.all(
              color: (running ? const Color(0xFF10B981) : Colors.orange).withValues(alpha: 0.4),
            ),
          ),
          child: Row(
            children: [
              Container(
                padding: const EdgeInsets.all(8),
                decoration: BoxDecoration(
                  color: (running ? const Color(0xFF10B981) : Colors.orange).withValues(alpha: 0.16),
                  borderRadius: BorderRadius.circular(8),
                ),
                child: Icon(
                  Icons.enhanced_encryption,
                  color: running ? const Color(0xFF10B981) : Colors.orange,
                  size: 22,
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        const Text(
                          'The Praetorian Guard — OpenBao Vault',
                          style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14.5),
                        ),
                        const SizedBox(width: 8),
                        Container(
                          padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                          decoration: BoxDecoration(
                            color: (running ? const Color(0xFF10B981) : Colors.orange).withValues(alpha: 0.18),
                            borderRadius: BorderRadius.circular(6),
                          ),
                          child: Text(
                            running ? (healthy ? 'HEALTHY' : 'RUNNING') : 'STOPPED',
                            style: TextStyle(
                              fontSize: 10,
                              fontWeight: FontWeight.w700,
                              color: running ? const Color(0xFF10B981) : Colors.orange,
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 3),
                    Text(
                      'Internal DNS: http://$dns  ·  Ingress: $ingressUrl'
                      '${version.isNotEmpty ? '  ·  OpenBao v$version' : ''}'
                      '${latencyMs != null && running ? '  ·  ${latencyMs}ms' : ''}',
                      style: TextStyle(
                        fontSize: 11.5,
                        color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.7),
                      ),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              OutlinedButton.icon(
                icon: const Icon(Icons.copy, size: 15),
                label: const Text('Copy Token'),
                onPressed: _copyVaultRootToken,
              ),
              const SizedBox(width: 6),
              OutlinedButton.icon(
                icon: const Icon(Icons.sync, size: 15),
                label: const Text('Sync'),
                onPressed: _praetorianBusy ? null : _syncPraetorianVault,
              ),
              const SizedBox(width: 6),
              OutlinedButton.icon(
                icon: const Icon(Icons.open_in_new, size: 15),
                label: const Text('OpenBao UI'),
                onPressed: () => html.window.open(ingressUrl, '_blank'),
              ),
              const SizedBox(width: 6),
              FilledButton.icon(
                icon: const Icon(Icons.add, size: 16),
                label: const Text('New Secret'),
                onPressed: () => _showPraetorianSecretDialog(context),
              ),
            ],
          ),
        ),
        const SizedBox(height: 10),
        // Compose usage legend
        Container(
          width: double.infinity,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
          decoration: BoxDecoration(
            color: isDark ? const Color(0xFF161B22) : const Color(0xFFF1F5F9),
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: Theme.of(context).dividerColor),
          ),
          child: const Wrap(
            spacing: 16,
            runSpacing: 4,
            children: [
              Text('Compose: DB_PASSWORD=\${secret:NAME}', style: TextStyle(fontFamily: 'monospace', fontSize: 11.5)),
              Text('Label: gbnt.secret.ENV_KEY=NAME', style: TextStyle(fontFamily: 'monospace', fontSize: 11.5)),
              Text('Batch: gbnt.secrets=A,B', style: TextStyle(fontFamily: 'monospace', fontSize: 11.5)),
              Text('Vault DNS: gbnt.secret.vault_addr=true', style: TextStyle(fontFamily: 'monospace', fontSize: 11.5)),
            ],
          ),
        ),
        const SizedBox(height: 14),
        // Secrets list
        Expanded(
          child: _praetorianLoading
              ? const Center(child: CircularProgressIndicator())
              : _praetorianSecrets.isEmpty
                  ? Center(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.lock_open_outlined, size: 48, color: Colors.grey.withValues(alpha: 0.6)),
                          const SizedBox(height: 12),
                          const Text('No encrypted secrets stored yet.'),
                          const SizedBox(height: 8),
                          FilledButton.tonalIcon(
                            icon: const Icon(Icons.add),
                            label: const Text('Create first secret'),
                            onPressed: () => _showPraetorianSecretDialog(context),
                          ),
                        ],
                      ),
                    )
                  : ListView.separated(
                      itemCount: _praetorianSecrets.length,
                      separatorBuilder: (_, _) => const SizedBox(height: 8),
                      itemBuilder: (ctx, i) {
                        final s = _praetorianSecrets[i];
                        return Card(
                          elevation: 0,
                          shape: RoundedRectangleBorder(
                            borderRadius: BorderRadius.circular(10),
                            side: BorderSide(color: Theme.of(context).dividerColor),
                          ),
                          child: ListTile(
                            leading: CircleAvatar(
                              backgroundColor: const Color(0xFF10B981).withValues(alpha: 0.14),
                              child: const Icon(Icons.key, color: Color(0xFF10B981), size: 20),
                            ),
                            title: Row(
                              children: [
                                Text(s.name, style: const TextStyle(fontWeight: FontWeight.w700, fontFamily: 'monospace')),
                                const SizedBox(width: 8),
                                _secBadge('v${s.version}', Colors.blueAccent),
                                const SizedBox(width: 6),
                                _secBadge(s.scope, s.scope == 'global' ? Colors.teal : Colors.deepPurpleAccent),
                                const SizedBox(width: 6),
                                _secBadge(
                                  s.syncedToBao ? 'OpenBao synced' : 'SQLite only',
                                  s.syncedToBao ? const Color(0xFF10B981) : Colors.orange,
                                ),
                              ],
                            ),
                            subtitle: Text(
                              'Hint: ${s.valueHint}'
                              '${s.description.isNotEmpty ? '  ·  ${s.description}' : ''}'
                              '  ·  Updated by ${s.createdBy}',
                              style: const TextStyle(fontSize: 12),
                            ),
                            trailing: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Tooltip(
                                  message: 'Copy Compose placeholder',
                                  child: IconButton(
                                    icon: const Icon(Icons.copy, size: 18),
                                    onPressed: () {
                                      final placeholder = '\${secret:${s.name}}';
                                      Clipboard.setData(ClipboardData(text: placeholder));
                                      ScaffoldMessenger.of(context).showSnackBar(
                                        SnackBar(content: Text('Copied $placeholder')),
                                      );
                                    },
                                  ),
                                ),
                                Tooltip(
                                  message: 'Rotate / Edit value',
                                  child: IconButton(
                                    icon: const Icon(Icons.edit_outlined, size: 18),
                                    onPressed: () => _showPraetorianSecretDialog(context, existing: s),
                                  ),
                                ),
                                Tooltip(
                                  message: 'Delete secret',
                                  child: IconButton(
                                    icon: const Icon(Icons.delete_outline, color: Colors.redAccent, size: 18),
                                    onPressed: () => _confirmDeletePraetorianSecret(s),
                                  ),
                                ),
                              ],
                            ),
                          ),
                        );
                      },
                    ),
        ),
      ],
    );
  }

  Widget _secBadge(String label, Color color) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(5),
      ),
      child: Text(
        label,
        style: TextStyle(fontSize: 10.5, fontWeight: FontWeight.w600, color: color),
      ),
    );
  }

  Future<void> _copyVaultRootToken() async {
    try {
      final token = await ApiService.getPraetorianVaultToken();
      await Clipboard.setData(ClipboardData(text: token));
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('OpenBao root token copied to clipboard.')),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Error: $e'), backgroundColor: Colors.redAccent),
      );
    }
  }

  Future<void> _syncPraetorianVault() async {
    _praetorianSetBusy(true);
    try {
      final count = await ApiService.syncPraetorianVault();
      await _loadPraetorianSecrets();
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('Synced $count secret(s) to OpenBao.'),
          backgroundColor: const Color(0xFF10B981),
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Sync failed: $e'), backgroundColor: Colors.redAccent),
      );
    } finally {
      _praetorianSetBusy(false);
    }
  }

  Future<void> _showPraetorianSecretDialog(BuildContext context, {PraetorianSecret? existing}) async {
    final nameCtrl = TextEditingController(text: existing?.name ?? '');
    final valueCtrl = TextEditingController();
    final scopeCtrl = TextEditingController(text: existing?.scope ?? 'global');
    final descCtrl = TextEditingController(text: existing?.description ?? '');
    bool obscure = true;

    final saved = await showDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => AlertDialog(
          title: Text(existing == null ? 'New Encrypted Secret' : 'Rotate Secret: ${existing.name}'),
          content: SizedBox(
            width: 440,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  controller: nameCtrl,
                  enabled: existing == null,
                  decoration: const InputDecoration(
                    labelText: 'Secret Name',
                    hintText: 'PROD_DB_PASSWORD',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: valueCtrl,
                  obscureText: obscure,
                  decoration: InputDecoration(
                    labelText: existing == null ? 'Secret Value' : 'New Secret Value',
                    border: const OutlineInputBorder(),
                    suffixIcon: IconButton(
                      icon: Icon(obscure ? Icons.visibility : Icons.visibility_off),
                      onPressed: () => setDlg(() => obscure = !obscure),
                    ),
                  ),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: scopeCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Scope',
                    hintText: 'global or stack name',
                    border: OutlineInputBorder(),
                  ),
                ),
                const SizedBox(height: 12),
                TextField(
                  controller: descCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Description (optional)',
                    border: OutlineInputBorder(),
                  ),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
            FilledButton(
              onPressed: () async {
                try {
                  await ApiService.upsertPraetorianSecret(
                    name: nameCtrl.text.trim(),
                    value: valueCtrl.text,
                    scope: scopeCtrl.text.trim().isEmpty ? 'global' : scopeCtrl.text.trim(),
                    description: descCtrl.text.trim(),
                  );
                  if (ctx.mounted) Navigator.pop(ctx, true);
                } catch (e) {
                  if (ctx.mounted) {
                    ScaffoldMessenger.of(ctx).showSnackBar(
                      SnackBar(content: Text('Error: $e'), backgroundColor: Colors.redAccent),
                    );
                  }
                }
              },
              child: const Text('Save Encrypted'),
            ),
          ],
        ),
      ),
    );

    if (saved == true) {
      await _loadPraetorianSecrets();
    }
  }

  Future<void> _confirmDeletePraetorianSecret(PraetorianSecret secret) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('Delete ${secret.name}?'),
        content: const Text(
          'This removes the secret from both SQLite and OpenBao. Running stacks referencing it will fail on next redeploy.',
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: Colors.redAccent),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await ApiService.deletePraetorianSecret(secret.id);
      await _loadPraetorianSecrets();
    }
  }
}
