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
    final isAdmin = widget.state.currentUser == null ||
        widget.state.currentUser!.role.toLowerCase() == 'admin';

    final scopes = <String>{'ALL', 'global'};
    for (final s in _praetorianSecrets) {
      if (s.scope.isNotEmpty) scopes.add(s.scope);
    }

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
                          'vault-secrets — OpenBao Manager',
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
              Wrap(
                spacing: 6,
                runSpacing: 6,
                children: [
                  OutlinedButton.icon(
                    icon: const Icon(Icons.download_outlined, size: 15),
                    label: const Text('Import ← OpenBao'),
                    onPressed: (!isAdmin || _praetorianBusy || !running) ? null : _importFromOpenBao,
                  ),
                  OutlinedButton.icon(
                    icon: const Icon(Icons.sync, size: 15),
                    label: const Text('Sync → OpenBao'),
                    onPressed: (!isAdmin || _praetorianBusy || !running) ? null : _syncPraetorianVault,
                  ),
                  OutlinedButton.icon(
                    icon: const Icon(Icons.open_in_new, size: 15),
                    label: const Text('OpenBao UI'),
                    onPressed: () => html.window.open(ingressUrl, '_blank'),
                  ),
                  FilledButton.icon(
                    icon: const Icon(Icons.add, size: 16),
                    label: Text(_vaultSecretsSubView == 'tokens' ? 'New Token' : 'New Secret'),
                    onPressed: () => _vaultSecretsSubView == 'tokens'
                        ? _showCreateVaultTokenDialog(context)
                        : _showPraetorianSecretDialog(context),
                  ),
                ],
              ),
            ],
          ),
        ),
        const SizedBox(height: 12),

        // 2-view segmented control
        Row(
          children: [
            SegmentedButton<String>(
              segments: [
                ButtonSegment(
                  value: 'secrets',
                  icon: const Icon(Icons.key, size: 16),
                  label: Text('Secrets KV v2 (${_praetorianSecrets.length})'),
                ),
                ButtonSegment(
                  value: 'tokens',
                  icon: const Icon(Icons.token_outlined, size: 16),
                  label: Text('OpenBao Access Tokens (${_vaultTokens.length})'),
                ),
              ],
              selected: {_vaultSecretsSubView},
              onSelectionChanged: (sel) => _updateState(() => _vaultSecretsSubView = sel.first),
            ),
            const Spacer(),
            IconButton(
              tooltip: 'Refresh vault-secrets',
              icon: const Icon(Icons.refresh, size: 18),
              onPressed: _loadPraetorianSecrets,
            ),
          ],
        ),
        const SizedBox(height: 10),

        Expanded(
          child: _vaultSecretsSubView == 'tokens'
              ? _buildVaultTokensView(isDark, isAdmin)
              : _buildVaultKVView(isDark, isAdmin, scopes.toList()),
        ),
      ],
    );
  }

  Widget _buildVaultKVView(bool isDark, bool isAdmin, List<String> scopes) {
    final q = _vaultSecretSearch.trim().toLowerCase();
    final filtered = _praetorianSecrets.where((s) {
      if (_vaultSecretScopeFilter != 'ALL' && s.scope != _vaultSecretScopeFilter) return false;
      if (q.isNotEmpty) {
        return s.name.toLowerCase().contains(q) ||
            s.description.toLowerCase().contains(q) ||
            s.scope.toLowerCase().contains(q);
      }
      return true;
    }).toList();

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // Search & Scope filter
        Row(
          children: [
            Expanded(
              child: TextField(
                decoration: InputDecoration(
                  hintText: 'Search secrets by name, description or scope...',
                  prefixIcon: const Icon(Icons.search, size: 18),
                  isDense: true,
                  border: OutlineInputBorder(borderRadius: BorderRadius.circular(8)),
                ),
                onChanged: (v) => _updateState(() => _vaultSecretSearch = v),
              ),
            ),
            const SizedBox(width: 10),
            SizedBox(
              width: 180,
              child: DropdownButtonFormField<String>(
                initialValue: scopes.contains(_vaultSecretScopeFilter) ? _vaultSecretScopeFilter : 'ALL',
                decoration: InputDecoration(
                  labelText: 'Scope',
                  isDense: true,
                  border: OutlineInputBorder(borderRadius: BorderRadius.circular(8)),
                ),
                items: scopes
                    .map((sc) => DropdownMenuItem(value: sc, child: Text(sc, overflow: TextOverflow.ellipsis)))
                    .toList(),
                onChanged: (v) {
                  if (v != null) _updateState(() => _vaultSecretScopeFilter = v);
                },
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        // Compose usage legend
        Container(
          width: double.infinity,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 7),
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
        const SizedBox(height: 10),
        Expanded(
          child: _praetorianLoading
              ? const Center(child: CircularProgressIndicator())
              : filtered.isEmpty
                  ? Center(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.lock_open_outlined, size: 48, color: Colors.grey.withValues(alpha: 0.6)),
                          const SizedBox(height: 12),
                          Text(_praetorianSecrets.isEmpty
                              ? 'No encrypted secrets stored yet.'
                              : 'No secrets match your filter.'),
                          const SizedBox(height: 8),
                          if (_praetorianSecrets.isEmpty)
                            FilledButton.tonalIcon(
                              icon: const Icon(Icons.add),
                              label: const Text('Create first secret'),
                              onPressed: () => _showPraetorianSecretDialog(context),
                            ),
                        ],
                      ),
                    )
                  : ListView.separated(
                      itemCount: filtered.length,
                      separatorBuilder: (_, _) => const SizedBox(height: 8),
                      itemBuilder: (ctx, i) {
                        final s = filtered[i];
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
                                if (isAdmin)
                                  Tooltip(
                                    message: 'Reveal decrypted value (audited)',
                                    child: IconButton(
                                      icon: const Icon(Icons.visibility_outlined, size: 18),
                                      onPressed: () => _showRevealSecretDialog(s),
                                    ),
                                  ),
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
                                    onPressed: isAdmin ? () => _confirmDeletePraetorianSecret(s) : null,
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

  Widget _buildVaultTokensView(bool isDark, bool isAdmin) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // OpenBao Root Token Card
        Card(
          elevation: 0,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(10),
            side: BorderSide(color: Colors.amber.withValues(alpha: 0.45)),
          ),
          child: Padding(
            padding: const EdgeInsets.all(14),
            child: Row(
              children: [
                const Icon(Icons.admin_panel_settings_outlined, color: Colors.amber, size: 22),
                const SizedBox(width: 12),
                const Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text('OpenBao Root Token (Admin)', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 13.5)),
                      Text(
                        'Used for administrative login to OpenBao UI and internal control-plane sync. Encrypted at rest in SQLite.',
                        style: TextStyle(fontSize: 11.5, color: Colors.grey),
                      ),
                    ],
                  ),
                ),
                OutlinedButton.icon(
                  icon: const Icon(Icons.copy, size: 15),
                  label: const Text('Copy Root Token'),
                  onPressed: isAdmin ? _copyVaultRootToken : null,
                ),
                const SizedBox(width: 8),
                FilledButton.tonalIcon(
                  style: FilledButton.styleFrom(foregroundColor: Colors.orange),
                  icon: const Icon(Icons.autorenew, size: 15),
                  label: const Text('Rotate Root Token'),
                  onPressed: (isAdmin && !_praetorianBusy) ? _confirmRotateRootToken : null,
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 12),
        const Text(
          'Scoped App / Stack Access Tokens',
          style: TextStyle(fontWeight: FontWeight.bold, fontSize: 13),
        ),
        const SizedBox(height: 4),
        const Text(
          'Issue least-privilege OpenBao tokens (read-only or read-write) for applications connecting directly to http://vault.<domain>:8200.',
          style: TextStyle(fontSize: 11.5, color: Colors.grey),
        ),
        const SizedBox(height: 10),
        Expanded(
          child: _vaultTokens.isEmpty
              ? Center(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(Icons.token_outlined, size: 46, color: Colors.grey.withValues(alpha: 0.6)),
                      const SizedBox(height: 10),
                      const Text('No scoped access tokens created yet.'),
                      const SizedBox(height: 8),
                      if (isAdmin)
                        FilledButton.tonalIcon(
                          icon: const Icon(Icons.add),
                          label: const Text('Create access token'),
                          onPressed: () => _showCreateVaultTokenDialog(context),
                        ),
                    ],
                  ),
                )
              : ListView.separated(
                  itemCount: _vaultTokens.length,
                  separatorBuilder: (_, _) => const SizedBox(height: 8),
                  itemBuilder: (ctx, i) {
                    final t = _vaultTokens[i];
                    return Card(
                      elevation: 0,
                      shape: RoundedRectangleBorder(
                        borderRadius: BorderRadius.circular(10),
                        side: BorderSide(color: Theme.of(context).dividerColor),
                      ),
                      child: ListTile(
                        leading: CircleAvatar(
                          backgroundColor: (t.policy == 'read-write' ? Colors.orange : Colors.blueAccent).withValues(alpha: 0.14),
                          child: Icon(
                            Icons.token,
                            color: t.policy == 'read-write' ? Colors.orange : Colors.blueAccent,
                            size: 20,
                          ),
                        ),
                        title: Row(
                          children: [
                            Text(t.name, style: const TextStyle(fontWeight: FontWeight.w700, fontFamily: 'monospace')),
                            const SizedBox(width: 8),
                            _secBadge(t.policy, t.policy == 'read-write' ? Colors.orange : const Color(0xFF10B981)),
                            const SizedBox(width: 6),
                            _secBadge(t.scope, Colors.teal),
                            if (t.ttl.isNotEmpty) ...[
                              const SizedBox(width: 6),
                              _secBadge('TTL: ${t.ttl}', Colors.blueGrey),
                            ],
                          ],
                        ),
                        subtitle: Text(
                          'Hint: ${t.tokenHint}  ·  Created by ${t.createdBy}'
                          '${t.expiresAt != null ? '  ·  Expires: ${t.expiresAt}' : '  ·  No expiration'}',
                          style: const TextStyle(fontSize: 11.5),
                        ),
                        trailing: isAdmin
                            ? TextButton.icon(
                                style: TextButton.styleFrom(foregroundColor: Colors.redAccent),
                                icon: const Icon(Icons.block, size: 16),
                                label: const Text('Revoke'),
                                onPressed: () => _confirmRevokeVaultToken(t),
                              )
                            : null,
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

  Future<void> _showRevealSecretDialog(PraetorianSecret s) async {
    try {
      final value = await ApiService.revealPraetorianSecret(s.id);
      if (!mounted) return;
      await showDialog<void>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: Text('Secret Value: ${s.name}'),
          content: SizedBox(
            width: 440,
            child: SelectableText(
              value,
              style: const TextStyle(fontFamily: 'monospace', fontSize: 13),
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Close')),
            FilledButton.icon(
              icon: const Icon(Icons.copy, size: 15),
              label: const Text('Copy Value'),
              onPressed: () {
                Clipboard.setData(ClipboardData(text: value));
                Navigator.pop(ctx);
                ScaffoldMessenger.of(context).showSnackBar(
                  SnackBar(content: Text('Copied value for ${s.name}')),
                );
              },
            ),
          ],
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Reveal failed: $e'), backgroundColor: Colors.redAccent),
      );
    }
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

  Future<void> _confirmRotateRootToken() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Rotate OpenBao Root Token?'),
        content: const Text(
          'Generates a new 256-bit root token, restarts OpenBao, and re-syncs all encrypted SQLite secrets. Any previous root token sessions will be invalidated.',
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: Colors.orange),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Rotate Token'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    _praetorianSetBusy(true);
    try {
      final newToken = await ApiService.rotateVaultRootToken();
      await Clipboard.setData(ClipboardData(text: newToken));
      await _loadPraetorianSecrets();
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Root token rotated and copied to clipboard.'),
          backgroundColor: Color(0xFF10B981),
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Rotation failed: $e'), backgroundColor: Colors.redAccent),
      );
    } finally {
      _praetorianSetBusy(false);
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

  Future<void> _importFromOpenBao() async {
    _praetorianSetBusy(true);
    try {
      final count = await ApiService.importFromOpenBao();
      await _loadPraetorianSecrets();
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('Imported $count new secret(s) from OpenBao KV v2.'),
          backgroundColor: const Color(0xFF10B981),
        ),
      );
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('Import failed: $e'), backgroundColor: Colors.redAccent),
      );
    } finally {
      _praetorianSetBusy(false);
    }
  }

  Future<void> _showCreateVaultTokenDialog(BuildContext context) async {
    final nameCtrl = TextEditingController();
    final scopeCtrl = TextEditingController(text: 'global');
    String policy = 'read-only';
    String ttl = '168h';

    final res = await showDialog<Map<String, dynamic>>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setDlg) => AlertDialog(
          title: const Text('New OpenBao Access Token'),
          content: SizedBox(
            width: 420,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Token Name',
                    hintText: 'payments-api-ro',
                    border: OutlineInputBorder(),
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
                DropdownButtonFormField<String>(
                  initialValue: policy,
                  decoration: const InputDecoration(
                    labelText: 'Policy',
                    border: OutlineInputBorder(),
                  ),
                  items: const [
                    DropdownMenuItem(value: 'read-only', child: Text('read-only (KV read/list)')),
                    DropdownMenuItem(value: 'read-write', child: Text('read-write (KV CRUD)')),
                  ],
                  onChanged: (v) {
                    if (v != null) setDlg(() => policy = v);
                  },
                ),
                const SizedBox(height: 12),
                DropdownButtonFormField<String>(
                  initialValue: ttl,
                  decoration: const InputDecoration(
                    labelText: 'TTL',
                    border: OutlineInputBorder(),
                  ),
                  items: const [
                    DropdownMenuItem(value: '24h', child: Text('24 hours')),
                    DropdownMenuItem(value: '168h', child: Text('7 days (168h)')),
                    DropdownMenuItem(value: '720h', child: Text('30 days (720h)')),
                    DropdownMenuItem(value: 'never', child: Text('No expiration')),
                  ],
                  onChanged: (v) {
                    if (v != null) setDlg(() => ttl = v);
                  },
                ),
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
            FilledButton(
              onPressed: () async {
                try {
                  final created = await ApiService.createVaultAccessToken(
                    name: nameCtrl.text.trim(),
                    scope: scopeCtrl.text.trim().isEmpty ? 'global' : scopeCtrl.text.trim(),
                    policy: policy,
                    ttl: ttl,
                  );
                  if (ctx.mounted) Navigator.pop(ctx, created);
                } catch (e) {
                  if (ctx.mounted) {
                    ScaffoldMessenger.of(ctx).showSnackBar(
                      SnackBar(content: Text('Error: $e'), backgroundColor: Colors.redAccent),
                    );
                  }
                }
              },
              child: const Text('Create Token'),
            ),
          ],
        ),
      ),
    );

    if (res != null && mounted) {
      await _loadPraetorianSecrets();
      final minted = res['token']?.toString() ?? '';
      if (minted.isNotEmpty && mounted) {
        await showDialog<void>(
          context: this.context,
          builder: (ctx) => AlertDialog(
            title: const Text('Access Token Created (Save Now)'),
            content: SizedBox(
              width: 460,
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const Text(
                    'Copy this token now. It is stored encrypted and will not be shown again in plaintext.',
                    style: TextStyle(fontSize: 12, color: Colors.orange),
                  ),
                  const SizedBox(height: 10),
                  SelectableText(minted, style: const TextStyle(fontFamily: 'monospace', fontSize: 12.5)),
                ],
              ),
            ),
            actions: [
              TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Close')),
              FilledButton.icon(
                icon: const Icon(Icons.copy, size: 15),
                label: const Text('Copy Token'),
                onPressed: () {
                  Clipboard.setData(ClipboardData(text: minted));
                  Navigator.pop(ctx);
                  ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(content: Text('Access token copied to clipboard.')),
                  );
                },
              ),
            ],
          ),
        );
      }
    }
  }

  Future<void> _confirmRevokeVaultToken(VaultAccessTokenModel t) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('Revoke token ${t.name}?'),
        content: const Text('Revokes the OpenBao accessor (if active) and removes the token record immediately.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: Colors.redAccent),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Revoke'),
          ),
        ],
      ),
    );
    if (ok == true) {
      await ApiService.revokeVaultAccessToken(t.id);
      await _loadPraetorianSecrets();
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
          title: Text(existing == null ? 'New Secret (vault-secrets)' : 'Rotate Secret: ${existing.name}'),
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
