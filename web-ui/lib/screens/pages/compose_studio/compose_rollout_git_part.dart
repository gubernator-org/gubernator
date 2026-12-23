part of '../compose_studio_page.dart';

extension _ComposeRolloutGitExt on _ComposeStudioPageState {
  Widget _buildRolloutCopilotTab(ThemeData theme, bool isDark) {
    final hasStaticPort = ComposeSmartMerger.hasStaticHostPort(
      _codeController.text,
      targetServiceName: _effectiveTargetService,
    );

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text('Zero-Downtime Rollout & Caddy Strategy', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14)),
        const SizedBox(height: 4),
        const Text(
          'Configure Blue-Green (warm standby for <1s rollback) or Rolling wave updates with Caddy readiness gates.',
          style: TextStyle(fontSize: 12, color: Colors.grey),
        ),
        const SizedBox(height: 12),
        if (hasStaticPort)
          Container(
            padding: const EdgeInsets.all(10),
            margin: const EdgeInsets.only(bottom: 12),
            decoration: BoxDecoration(
              color: Colors.amber.withValues(alpha: 0.14),
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: Colors.amber),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Row(
                  children: [
                    Icon(Icons.warning_amber_rounded, color: Colors.amber, size: 18),
                    SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        'Static host port detected on target service',
                        style: TextStyle(fontSize: 12, fontWeight: FontWeight.bold),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 4),
                const Text(
                  'On a single node, Blue & Green cannot bind the same host port simultaneously. Convert to internal Caddy routing for true Zero-Downtime.',
                  style: TextStyle(fontSize: 11),
                ),
                const SizedBox(height: 8),
                FilledButton.tonalIcon(
                  icon: const Icon(Icons.auto_fix_high, size: 15),
                  label: const Text('Adapt for Zero-Downtime (gbnt.caddy.port)'),
                  onPressed: () {
                    _applySmartMerge(ComposeSmartMerger.convertStaticPortToCaddyInternal(
                      _codeController.text,
                      _codeController.selection.baseOffset,
                      targetServiceName: _effectiveTargetService,
                    ));
                  },
                ),
              ],
            ),
          ),
        DropdownButtonFormField<String>(
          initialValue: _rolloutStrategy,
          decoration: const InputDecoration(labelText: 'Strategy (gbnt.deploy.strategy)', isDense: true),
          items: const [
            DropdownMenuItem(value: 'blue-green', child: Text('Blue-Green (Recommended with Caddy)')),
            DropdownMenuItem(value: 'rolling', child: Text('Rolling Update (Waves)')),
            DropdownMenuItem(value: 'recreate', child: Text('Recreate (Stop then Start)')),
          ],
          onChanged: (v) {
            if (v != null) _updateState(() => _rolloutStrategy = v);
          },
        ),
        const SizedBox(height: 10),
        Row(
          children: [
            Expanded(
              child: TextFormField(
                initialValue: _rolloutHealthUri,
                decoration: const InputDecoration(labelText: 'Health URI', hintText: '/health', isDense: true),
                onChanged: (v) => _rolloutHealthUri = v,
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: TextFormField(
                initialValue: _rolloutDrainGrace,
                decoration: const InputDecoration(labelText: 'Drain Grace', hintText: '10s', isDense: true),
                onChanged: (v) => _rolloutDrainGrace = v,
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          dense: true,
          title: const Text('Keep Warm Standby (Instant <1s Rollback)', style: TextStyle(fontSize: 12)),
          subtitle: const Text('gbnt.deploy.keep_standby', style: TextStyle(fontSize: 10, color: Colors.grey)),
          value: _rolloutKeepStandby,
          onChanged: (v) => _updateState(() => _rolloutKeepStandby = v),
        ),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          dense: true,
          title: const Text('Auto-Promote After Healthcheck', style: TextStyle(fontSize: 12)),
          subtitle: const Text('When OFF, exposes Preview URL (<slot>.<host>) awaiting approval', style: TextStyle(fontSize: 10, color: Colors.grey)),
          value: _rolloutAutoPromote,
          onChanged: (v) => _updateState(() => _rolloutAutoPromote = v),
        ),
        if (_rolloutStrategy == 'rolling') ...[
          const SizedBox(height: 6),
          Row(
            children: [
              Expanded(
                child: TextFormField(
                  initialValue: _rolloutBatchSize,
                  decoration: const InputDecoration(labelText: 'Batch Size', isDense: true),
                  onChanged: (v) => _rolloutBatchSize = v,
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: DropdownButtonFormField<String>(
                  initialValue: _rolloutFailureAction,
                  decoration: const InputDecoration(labelText: 'On Failure', isDense: true),
                  items: const [
                    DropdownMenuItem(value: 'rollback', child: Text('Rollback')),
                    DropdownMenuItem(value: 'pause', child: Text('Pause')),
                  ],
                  onChanged: (v) {
                    if (v != null) _updateState(() => _rolloutFailureAction = v);
                  },
                ),
              ),
            ],
          ),
        ],
        const SizedBox(height: 14),
        SizedBox(
          width: double.infinity,
          child: FilledButton.icon(
            icon: const Icon(Icons.add_task, size: 16),
            label: Text('Inject Rollout Labels into $_effectiveTargetService'),
            onPressed: () {
              _applySmartMerge(ComposeSmartMerger.mergeDeployStrategy(
                _codeController.text,
                _codeController.selection.baseOffset,
                strategy: _rolloutStrategy,
                healthUri: _rolloutHealthUri,
                drainGrace: _rolloutDrainGrace,
                keepStandby: _rolloutKeepStandby,
                autoPromote: _rolloutAutoPromote,
                batchSize: _rolloutBatchSize,
                failureAction: _rolloutFailureAction,
                targetServiceName: _effectiveTargetService,
              ));
            },
          ),
        ),
      ],
    );
  }

  Widget _buildGitVolumesCopilotTab(ThemeData theme, bool isDark) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const Text('Git-Backed Volumes (gbnt.git.*)', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14)),
        const SizedBox(height: 4),
        const Text(
          'Mount files from a Git repository with immutable release-dir snapshots (safe for Blue-Green & Rollback) or inplace updates.',
          style: TextStyle(fontSize: 12, color: Colors.grey),
        ),
        const SizedBox(height: 12),
        TextFormField(
          controller: _gitRepoCtrl,
          decoration: const InputDecoration(
            labelText: 'Repository URL',
            hintText: 'https://github.com/org/my-site.git',
            isDense: true,
          ),
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: TextFormField(
                controller: _gitBranchCtrl,
                decoration: const InputDecoration(labelText: 'Branch / Tag / SHA', isDense: true),
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: TextFormField(
                controller: _gitSubpathCtrl,
                decoration: const InputDecoration(labelText: 'Subpath (optional)', hintText: 'dist', isDense: true),
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: DropdownButtonFormField<String>(
                initialValue: _gitCreds.any((c) => c.name == _gitAuthAlias) ? _gitAuthAlias : '',
                decoration: const InputDecoration(labelText: 'Credential Alias', isDense: true),
                items: [
                  const DropdownMenuItem(value: '', child: Text('None (Public Repo)')),
                  ..._gitCreds.map((c) => DropdownMenuItem(value: c.name, child: Text('${c.name} (${c.authType})'))),
                ],
                onChanged: (v) => _updateState(() => _gitAuthAlias = v ?? ''),
              ),
            ),
            IconButton(
              tooltip: 'Add new Git credential',
              icon: const Icon(Icons.add_circle_outline, size: 18),
              onPressed: () => _showQuickAddGitCredentialDialog(context),
            ),
            IconButton(
              tooltip: 'Reload credentials',
              icon: const Icon(Icons.refresh, size: 18),
              onPressed: _loadGitCredentialsForStudio,
            ),
          ],
        ),
        const SizedBox(height: 8),
        TextFormField(
          controller: _gitHostPathCtrl,
          decoration: const InputDecoration(
            labelText: 'Host Volume Path',
            hintText: '/var/contenedores/my-app/www',
            isDense: true,
          ),
        ),
        const SizedBox(height: 8),
        TextFormField(
          controller: _gitContainerPathCtrl,
          decoration: const InputDecoration(
            labelText: 'Container Mount Path',
            hintText: '/usr/share/nginx/html',
            isDense: true,
          ),
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            Expanded(
              child: DropdownButtonFormField<String>(
                initialValue: _gitStrategy,
                decoration: const InputDecoration(labelText: 'Mount Strategy', isDense: true),
                items: const [
                  DropdownMenuItem(value: 'release-dir', child: Text('release-dir (Zero-Downtime)')),
                  DropdownMenuItem(value: 'inplace', child: Text('inplace (Hot Sync)')),
                ],
                onChanged: (v) {
                  if (v != null) _updateState(() => _gitStrategy = v);
                },
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: DropdownButtonFormField<String>(
                initialValue: _gitSyncMode,
                decoration: const InputDecoration(labelText: 'Sync Trigger', isDense: true),
                items: const [
                  DropdownMenuItem(value: 'on-deploy', child: Text('on-deploy')),
                  DropdownMenuItem(value: 'manual', child: Text('manual')),
                  DropdownMenuItem(value: 'poll', child: Text('poll')),
                  DropdownMenuItem(value: 'webhook', child: Text('webhook')),
                ],
                onChanged: (v) {
                  if (v != null) _updateState(() => _gitSyncMode = v);
                },
              ),
            ),
          ],
        ),
        if (_gitSyncMode == 'poll') ...[
          const SizedBox(height: 8),
          TextFormField(
            controller: _gitIntervalCtrl,
            decoration: const InputDecoration(labelText: 'Poll Interval', hintText: '5m', isDense: true),
          ),
        ],
        if (_gitStrategy == 'inplace') ...[
          const SizedBox(height: 8),
          TextFormField(
            controller: _gitPostReloadCtrl,
            decoration: const InputDecoration(labelText: 'Post-Reload Command', hintText: 'nginx -s reload', isDense: true),
          ),
        ],
        if (_gitTestResult.isNotEmpty) ...[
          const SizedBox(height: 8),
          Text(
            _gitTestResult,
            style: TextStyle(
              fontSize: 11,
              color: _gitTestResult.startsWith('✓') ? const Color(0xFF10B981) : Colors.redAccent,
            ),
          ),
        ],
        const SizedBox(height: 12),
        Row(
          children: [
            OutlinedButton.icon(
              icon: _gitTesting
                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                  : const Icon(Icons.network_check, size: 16),
              label: const Text('Test Git'),
              onPressed: _gitTesting
                  ? null
                  : () async {
                      _updateState(() {
                        _gitTesting = true;
                        _gitTestResult = '';
                      });
                      final res = await ApiService.testGitConnection(
                        repo: _gitRepoCtrl.text.trim(),
                        branch: _gitBranchCtrl.text.trim(),
                        auth: _gitAuthAlias,
                      );
                      final ok = res['ok'] == true;
                      final branches = (res['branches'] as List?)?.join(', ') ?? '';
                      _updateState(() {
                        _gitTesting = false;
                        _gitTestResult = ok
                            ? '✓ Connected! Branches: $branches'
                            : '✗ ${res['error'] ?? 'Connection failed'}';
                      });
                    },
            ),
            const SizedBox(width: 8),
            Expanded(
              child: FilledButton.icon(
                icon: const Icon(Icons.cloud_download_outlined, size: 16),
                label: const Text('Inject Volume & Labels'),
                onPressed: () {
                  if (_gitRepoCtrl.text.trim().isEmpty || _gitHostPathCtrl.text.trim().isEmpty) {
                    _updateState(() => _gitTestResult = '✗ Repo URL and Host Path are required.');
                    return;
                  }
                  _applySmartMerge(ComposeSmartMerger.mergeGitVolume(
                    _codeController.text,
                    _codeController.selection.baseOffset,
                    repo: _gitRepoCtrl.text.trim(),
                    branch: _gitBranchCtrl.text.trim(),
                    hostPath: _gitHostPathCtrl.text.trim(),
                    containerPath: _gitContainerPathCtrl.text.trim(),
                    subpath: _gitSubpathCtrl.text.trim(),
                    authAlias: _gitAuthAlias,
                    strategy: _gitStrategy,
                    syncMode: _gitSyncMode,
                    interval: _gitIntervalCtrl.text.trim(),
                    postReload: _gitPostReloadCtrl.text.trim(),
                    targetServiceName: _effectiveTargetService,
                  ));
                },
              ),
            ),
          ],
        ),
      ],
    );
  }

  Future<void> _showQuickAddGitCredentialDialog(BuildContext ctx) async {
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
              Icon(Icons.vpn_key_outlined, size: 20),
              SizedBox(width: 8),
              Text('New Git Credential'),
            ],
          ),
          content: SizedBox(
            width: 440,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                TextField(
                  controller: nameCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Alias Name (e.g. github-prod)',
                    helperText: 'Stored encrypted (AES-256-GCM) in Security Vault',
                    isDense: true,
                  ),
                ),
                const SizedBox(height: 10),
                DropdownButtonFormField<String>(
                  initialValue: authType,
                  decoration: const InputDecoration(labelText: 'Auth Type', isDense: true),
                  items: const [
                    DropdownMenuItem(value: 'https_token', child: Text('HTTPS Token (PAT)')),
                    DropdownMenuItem(value: 'ssh_key', child: Text('SSH Private Key')),
                  ],
                  onChanged: (v) {
                    if (v != null) setDState(() => authType = v);
                  },
                ),
                if (authType == 'https_token') ...[
                  const SizedBox(height: 10),
                  TextField(
                    controller: userCtrl,
                    decoration: const InputDecoration(labelText: 'Username', isDense: true),
                  ),
                ],
                const SizedBox(height: 10),
                TextField(
                  controller: secretCtrl,
                  obscureText: authType == 'https_token',
                  maxLines: authType == 'ssh_key' ? 5 : 1,
                  decoration: InputDecoration(
                    labelText: authType == 'ssh_key' ? 'SSH Private Key' : 'Token / PAT',
                    border: const OutlineInputBorder(),
                    isDense: true,
                  ),
                ),
                if (errorMsg != null) ...[
                  const SizedBox(height: 8),
                  Text(errorMsg!, style: const TextStyle(color: Colors.redAccent, fontSize: 11)),
                ],
              ],
            ),
          ),
          actions: [
            TextButton(onPressed: () => Navigator.pop(dCtx), child: const Text('Cancel')),
            FilledButton.icon(
              icon: saving
                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
                  : const Icon(Icons.lock, size: 15),
              label: const Text('Save'),
              onPressed: saving
                  ? null
                  : () async {
                      final alias = nameCtrl.text.trim();
                      setDState(() {
                        saving = true;
                        errorMsg = null;
                      });
                      final res = await ApiService.createGitCredential(
                        name: alias,
                        authType: authType,
                        username: userCtrl.text.trim(),
                        secret: secretCtrl.text.trim(),
                      );
                      final code = res['_statusCode'] as int? ?? 500;
                      if (code == 201 || code == 200) {
                        await _loadGitCredentialsForStudio();
                        _updateState(() => _gitAuthAlias = alias);
                        if (dCtx.mounted) Navigator.pop(dCtx);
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
    nameCtrl.dispose();
    userCtrl.dispose();
    secretCtrl.dispose();
  }
}
