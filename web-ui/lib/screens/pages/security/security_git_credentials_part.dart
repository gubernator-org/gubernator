part of '../security_page.dart';

extension _SecurityGitCredentialsExt on _SecurityPageState {
  Widget _buildGitCredentialsTab(bool isDark, Color primaryColor) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Icon(Icons.vpn_key_outlined, color: primaryColor, size: 22),
            const SizedBox(width: 8),
            const Text(
              'Git Credentials Vault (AES-256-GCM)',
              style: TextStyle(fontSize: 16, fontWeight: FontWeight.bold),
            ),
            const Spacer(),
            OutlinedButton.icon(
              icon: const Icon(Icons.refresh, size: 16),
              label: const Text('Refresh'),
              onPressed: _loadGitCredentials,
            ),
            const SizedBox(width: 8),
            FilledButton.icon(
              icon: const Icon(Icons.add, size: 16),
              label: const Text('Add Credential'),
              onPressed: () => _showAddGitCredentialDialog(context),
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          'Secrets are encrypted at rest with AES-256-GCM and stay on the Manager. '
          'Compose labels reference only the alias (e.g. gbnt.git.auth=github-prod).',
          style: TextStyle(
            fontSize: 12,
            color: Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.65),
          ),
        ),
        const SizedBox(height: 16),
        Expanded(
          child: _gitCredsLoading
              ? const Center(child: CircularProgressIndicator())
              : _gitCredentials.isEmpty
                  ? Center(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.key_off_outlined, size: 48, color: Colors.grey.withValues(alpha: 0.6)),
                          const SizedBox(height: 12),
                          const Text('No Git credentials stored yet.'),
                          const SizedBox(height: 8),
                          FilledButton.tonalIcon(
                            icon: const Icon(Icons.add),
                            label: const Text('Add first credential'),
                            onPressed: () => _showAddGitCredentialDialog(context),
                          ),
                        ],
                      ),
                    )
                  : ListView.separated(
                      itemCount: _gitCredentials.length,
                      separatorBuilder: (_, _) => const SizedBox(height: 8),
                      itemBuilder: (ctx, i) {
                        final cred = _gitCredentials[i];
                        final isSSH = cred.authType == 'ssh_key';
                        return Card(
                          elevation: 0,
                          shape: RoundedRectangleBorder(
                            borderRadius: BorderRadius.circular(10),
                            side: BorderSide(color: Theme.of(context).dividerColor),
                          ),
                          child: ListTile(
                            leading: CircleAvatar(
                              backgroundColor: (isSSH ? Colors.purple : Colors.blue).withValues(alpha: 0.15),
                              child: Icon(
                                isSSH ? Icons.terminal : Icons.token_outlined,
                                color: isSSH ? Colors.purpleAccent : Colors.blueAccent,
                                size: 20,
                              ),
                            ),
                            title: Row(
                              children: [
                                Text(cred.name, style: const TextStyle(fontWeight: FontWeight.bold)),
                                const SizedBox(width: 8),
                                Container(
                                  padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                  decoration: BoxDecoration(
                                    color: primaryColor.withValues(alpha: 0.12),
                                    borderRadius: BorderRadius.circular(6),
                                  ),
                                  child: Text(
                                    isSSH ? 'SSH KEY' : 'HTTPS TOKEN',
                                    style: TextStyle(fontSize: 10, fontWeight: FontWeight.bold, color: primaryColor),
                                  ),
                                ),
                              ],
                            ),
                            subtitle: Text(
                              'Alias: gbnt.git.auth=${cred.name}  •  Hint: ${cred.secretHint}'
                              '${cred.username.isNotEmpty ? '  •  User: ${cred.username}' : ''}',
                              style: const TextStyle(fontSize: 12),
                            ),
                            trailing: IconButton(
                              tooltip: 'Delete Credential',
                              icon: const Icon(Icons.delete_outline, color: Colors.redAccent),
                              onPressed: () async {
                                final ok = await ApiService.deleteGitCredential(cred.id);
                                if (ok) {
                                  _loadGitCredentials();
                                } else if (mounted) {
                                  ScaffoldMessenger.of(context).showSnackBar(
                                    const SnackBar(content: Text('Failed to delete credential (Admin role required).')),
                                  );
                                }
                              },
                            ),
                          ),
                        );
                      },
                    ),
        ),
      ],
    );
  }

  Future<void> _showAddGitCredentialDialog(BuildContext ctx) async {
    final nameCtrl = TextEditingController();
    final userCtrl = TextEditingController(text: 'git');
    final secretCtrl = TextEditingController();
    String authType = 'https_token';
    bool saving = false;
    String? errorMsg;

    await showDialog(
      context: ctx,
      builder: (dCtx) => StatefulBuilder(
        builder: (dCtx, setDState) => AlertDialog(
          title: const Row(
            children: [
              Icon(Icons.vpn_key_outlined),
              SizedBox(width: 8),
              Text('Add Git Credential'),
            ],
          ),
          content: SizedBox(
            width: 480,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                TextField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Alias Name (e.g. github-prod)',
                    helperText: 'Used in Compose label: gbnt.git.auth=<alias>',
                  ),
                ),
                const SizedBox(height: 12),
                DropdownButtonFormField<String>(
                  initialValue: authType,
                  decoration: const InputDecoration(labelText: 'Authentication Type'),
                  items: const [
                    DropdownMenuItem(value: 'https_token', child: Text('HTTPS Personal Access Token (PAT)')),
                    DropdownMenuItem(value: 'ssh_key', child: Text('SSH Private Deploy Key')),
                  ],
                  onChanged: (v) {
                    if (v != null) setDState(() => authType = v);
                  },
                ),
                if (authType == 'https_token') ...[
                  const SizedBox(height: 12),
                  TextField(
                    controller: userCtrl,
                    decoration: const InputDecoration(labelText: 'Username (default: git)'),
                  ),
                ],
                const SizedBox(height: 12),
                TextField(
                  controller: secretCtrl,
                  obscureText: authType == 'https_token',
                  maxLines: authType == 'ssh_key' ? 6 : 1,
                  decoration: InputDecoration(
                    labelText: authType == 'ssh_key' ? 'SSH Private Key (PEM/OpenSSH)' : 'Personal Access Token',
                    border: const OutlineInputBorder(),
                  ),
                ),
                if (errorMsg != null) ...[
                  const SizedBox(height: 8),
                  Text(errorMsg!, style: const TextStyle(color: Colors.redAccent, fontSize: 12)),
                ],
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(dCtx), child: const Text('Cancel')),
            FilledButton.icon(
              icon: saving
                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                  : const Icon(Icons.lock),
              label: const Text('Encrypt & Save'),
              onPressed: saving
                  ? null
                  : () async {
                      setDState(() {
                        saving = true;
                        errorMsg = null;
                      });
                      final res = await ApiService.createGitCredential(
                        name: nameCtrl.text.trim(),
                        authType: authType,
                        username: userCtrl.text.trim(),
                        secret: secretCtrl.text.trim(),
                      );
                      final code = res['_statusCode'] as int? ?? 500;
                      if (code == 201 || code == 200) {
                        if (dCtx.mounted) Navigator.pop(dCtx);
                        _loadGitCredentials();
                      } else {
                        setDState(() {
                          saving = false;
                          errorMsg = res['error']?.toString() ?? 'Failed ($code)';
                        });
                      }
                    },
            ),
          ],
        ),
      ),
    );
  }
}
