part of '../compose_studio_page.dart';

extension _ComposeSecretsExt on _ComposeStudioPageState {
  Widget _buildSecretsCopilotTab(ThemeData theme, bool isDark) {
    final dns = widget.state.modules.vaultDns;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text(
          'The Praetorian Guard — Secrets & OpenBao',
          style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14),
        ),
        const SizedBox(height: 4),
        const Text(
          'Inject encrypted secrets from Gubernator DB / OpenBao without storing plaintext passwords in Compose.',
          style: TextStyle(fontSize: 12, color: Colors.grey),
        ),
        const SizedBox(height: 12),

        // OpenBao DNS info card
        Container(
          width: double.infinity,
          padding: const EdgeInsets.all(10),
          decoration: BoxDecoration(
            color: const Color(0xFF10B981).withValues(alpha: 0.1),
            borderRadius: BorderRadius.circular(8),
            border: Border.all(color: const Color(0xFF10B981).withValues(alpha: 0.35)),
          ),
          child: Row(
            children: [
              const Icon(Icons.dns, color: Color(0xFF10B981), size: 18),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'OpenBao DNS: http://$dns',
                      style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w700),
                    ),
                    Text(
                      widget.state.modules.vaultRunning
                          ? 'Active on gbnt-net · CoreDNS & Caddy ready'
                          : 'Container stopped — toggle module on Overview to start OpenBao',
                      style: TextStyle(
                        fontSize: 11,
                        color: theme.colorScheme.onSurface.withValues(alpha: 0.65),
                      ),
                    ),
                  ],
                ),
              ),
              IconButton(
                tooltip: 'Refresh secrets list',
                icon: const Icon(Icons.refresh, size: 18),
                onPressed: _loadStudioSecrets,
              ),
            ],
          ),
        ),
        const SizedBox(height: 10),

        // Quick snippets
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            FilledButton.tonalIcon(
              icon: const Icon(Icons.link, size: 15),
              label: const Text('Inject VAULT_ADDR DNS'),
              onPressed: () {
                _applySmartMerge(ComposeSmartMerger.mergeLabels(
                  _codeController.text,
                  _codeController.selection.baseOffset,
                  const [MapEntry('gbnt.secret.vault_addr', 'true')],
                  targetServiceName: _effectiveTargetService,
                ));
              },
            ),
            OutlinedButton.icon(
              icon: const Icon(Icons.playlist_add, size: 15),
              label: const Text('Batch gbnt.secrets'),
              onPressed: () {
                _applySmartMerge(ComposeSmartMerger.mergeLabels(
                  _codeController.text,
                  _codeController.selection.baseOffset,
                  const [MapEntry('gbnt.secrets', 'DB_PASSWORD,API_KEY')],
                  targetServiceName: _effectiveTargetService,
                ));
              },
            ),
            FilledButton.icon(
              icon: const Icon(Icons.add, size: 15),
              label: const Text('New Secret'),
              onPressed: () => _showQuickCreateSecretDialog(context),
            ),
          ],
        ),
        const SizedBox(height: 14),
        const Divider(height: 1),
        const SizedBox(height: 10),

        Text(
          'Stored Secrets (${_studioSecrets.length})',
          style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 12.5),
        ),
        const SizedBox(height: 8),

        if (_studioSecretsLoading)
          const Center(
            child: Padding(
              padding: EdgeInsets.all(16),
              child: CircularProgressIndicator(strokeWidth: 2),
            ),
          )
        else if (_studioSecrets.isEmpty)
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(14),
            decoration: BoxDecoration(
              color: isDark ? const Color(0xFF161B22) : const Color(0xFFF8FAFC),
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: theme.dividerColor),
            ),
            child: const Text(
              'No secrets found yet. Click "New Secret" to store an encrypted secret and inject it into your service.',
              style: TextStyle(fontSize: 12, color: Colors.grey),
            ),
          )
        else
          ..._studioSecrets.map((s) {
            return Container(
              margin: const EdgeInsets.only(bottom: 8),
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: isDark ? const Color(0xFF161B22) : const Color(0xFFF8FAFC),
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: theme.dividerColor),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      const Icon(Icons.key, size: 15, color: Color(0xFF10B981)),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          s.name,
                          style: const TextStyle(
                            fontFamily: 'monospace',
                            fontWeight: FontWeight.w700,
                            fontSize: 12,
                          ),
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                      Text(
                        'v${s.version} · ${s.scope}',
                        style: TextStyle(
                          fontSize: 10.5,
                          color: theme.colorScheme.onSurface.withValues(alpha: 0.55),
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 8),
                  Wrap(
                    spacing: 6,
                    runSpacing: 6,
                    children: [
                      OutlinedButton.icon(
                        style: OutlinedButton.styleFrom(
                          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                          minimumSize: Size.zero,
                          tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                        ),
                        icon: const Icon(Icons.label_outline, size: 14),
                        label: const Text('Label', style: TextStyle(fontSize: 11)),
                        onPressed: () {
                          _applySmartMerge(ComposeSmartMerger.mergeLabels(
                            _codeController.text,
                            _codeController.selection.baseOffset,
                            [MapEntry('gbnt.secret.${s.name}', s.name)],
                            targetServiceName: _effectiveTargetService,
                          ));
                        },
                      ),
                      OutlinedButton.icon(
                        style: OutlinedButton.styleFrom(
                          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                          minimumSize: Size.zero,
                          tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                        ),
                        icon: const Icon(Icons.code, size: 14),
                        label: Text('\${secret:${s.name}}', style: const TextStyle(fontSize: 11)),
                        onPressed: () {
                          _applySmartMerge(ComposeSmartMerger.mergeEnvironment(
                            _codeController.text,
                            _codeController.selection.baseOffset,
                            [MapEntry(s.name, '\${secret:${s.name}}')],
                            targetServiceName: _effectiveTargetService,
                          ));
                        },
                      ),
                    ],
                  ),
                ],
              ),
            );
          }),
      ],
    );
  }

  Future<void> _showQuickCreateSecretDialog(BuildContext context) async {
    final nameCtrl = TextEditingController();
    final valueCtrl = TextEditingController();
    final scopeCtrl = TextEditingController(text: 'global');

    final created = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('New Praetorian Secret'),
        content: SizedBox(
          width: 400,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: nameCtrl,
                decoration: const InputDecoration(
                  labelText: 'Secret Name',
                  hintText: 'DB_PASSWORD',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: valueCtrl,
                obscureText: true,
                decoration: const InputDecoration(
                  labelText: 'Secret Value',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 10),
              TextField(
                controller: scopeCtrl,
                decoration: const InputDecoration(
                  labelText: 'Scope',
                  hintText: 'global or stack name',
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
    );
    if (created == true) {
      await _loadStudioSecrets();
    }
  }
}
