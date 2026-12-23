import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';

/// Unified modal for viewing deployment history, checking repository updates,
/// configuring a Git repository (when none is attached yet), and performing
/// zero-downtime updates, rollbacks, and rollforwards via Caddy + healthchecks.
class StackHistoryDialog extends StatefulWidget {
  final StackModel stack;
  final VoidCallback onChanged;

  const StackHistoryDialog({
    super.key,
    required this.stack,
    required this.onChanged,
  });

  @override
  State<StackHistoryDialog> createState() => _StackHistoryDialogState();
}

class _StackHistoryDialogState extends State<StackHistoryDialog> {
  bool _loading = true;
  bool _checkingUpdates = false;
  bool _acting = false;
  String? _statusMessage;
  bool _statusIsError = false;

  int _currentRev = 0;
  int _latestRev = 0;
  List<StackRevisionModel> _revisions = [];
  StackRevisionModel? _selectedRev;
  Map<String, dynamic>? _diffData;
  Map<String, dynamic>? _updatesReport;

  // Git repository configuration form state
  bool _showRepoForm = false;
  String _repoMode = 'volume'; // 'volume' | 'compose'
  String _selectedService = '';
  List<String> _serviceNames = [];
  List<GitCredentialModel> _credentials = [];
  String _selectedAuthAlias = '';
  late final TextEditingController _repoCtrl;
  late final TextEditingController _branchCtrl;
  late final TextEditingController _hostPathCtrl;
  late final TextEditingController _containerPathCtrl;
  late final TextEditingController _subpathCtrl;
  late final TextEditingController _composePathCtrl;

  @override
  void initState() {
    super.initState();
    _serviceNames = _extractServiceNames(widget.stack.rawComposeFile);
    _selectedService = _serviceNames.isNotEmpty ? _serviceNames.first : '';
    final slug = widget.stack.name.toLowerCase().replaceAll(RegExp(r'[^a-z0-9_-]+'), '-');
    _repoCtrl = TextEditingController(text: widget.stack.gitComposeRepo);
    _branchCtrl = TextEditingController(text: widget.stack.gitComposeBranch.isNotEmpty ? widget.stack.gitComposeBranch : 'main');
    _hostPathCtrl = TextEditingController(text: '/var/contenedores/$slug-repo');
    _containerPathCtrl = TextEditingController(text: '/usr/share/nginx/html');
    _subpathCtrl = TextEditingController();
    _composePathCtrl = TextEditingController(text: widget.stack.gitComposePath.isNotEmpty ? widget.stack.gitComposePath : 'docker-compose.yml');
    _loadInitial();
  }

  @override
  void dispose() {
    _repoCtrl.dispose();
    _branchCtrl.dispose();
    _hostPathCtrl.dispose();
    _containerPathCtrl.dispose();
    _subpathCtrl.dispose();
    _composePathCtrl.dispose();
    super.dispose();
  }

  List<String> _extractServiceNames(String composeRaw) {
    final names = <String>[];
    var inServices = false;
    for (final raw in composeRaw.split('\n')) {
      final trimmed = raw.trim();
      if (trimmed.isEmpty || trimmed.startsWith('#')) continue;
      final indent = raw.length - raw.trimLeft().length;
      if (indent == 0) {
        inServices = trimmed == 'services:';
        continue;
      }
      if (inServices && indent == 2 && trimmed.endsWith(':')) {
        final name = trimmed.substring(0, trimmed.length - 1).trim();
        if (name.isNotEmpty && !names.contains(name)) {
          names.add(name);
        }
      }
    }
    return names;
  }

  bool get _hasRepoConfigured {
    final report = _updatesReport;
    if (report != null) {
      final composeUpd = report['compose_update'] as Map<String, dynamic>?;
      if (composeUpd != null && composeUpd['source'] == 'gitops') return true;
      final gitVols = report['git_volume_updates'] as List?;
      if (gitVols != null && gitVols.isNotEmpty) return true;
    }
    return widget.stack.hasGitVolumes || widget.stack.gitComposeRepo.isNotEmpty;
  }

  bool get _hasAnyUpdate => _updatesReport?['has_any_update'] == true;

  void _prefillRepoFormFromReport(Map<String, dynamic>? report) {
    if (report == null) return;
    final composeUpd = report['compose_update'] as Map<String, dynamic>?;
    final gitVols = (report['git_volume_updates'] as List?) ?? [];
    if (gitVols.isNotEmpty) {
      final first = gitVols.first as Map<String, dynamic>;
      _repoMode = 'volume';
      final svc = first['service']?.toString() ?? '';
      if (svc.isNotEmpty && _serviceNames.contains(svc)) {
        _selectedService = svc;
      }
      if ((first['repo']?.toString() ?? '').isNotEmpty) {
        _repoCtrl.text = first['repo'].toString();
      }
      if ((first['branch']?.toString() ?? '').isNotEmpty) {
        _branchCtrl.text = first['branch'].toString();
      }
      if ((first['path']?.toString() ?? '').isNotEmpty) {
        _hostPathCtrl.text = first['path'].toString();
      }
    } else if (composeUpd != null && composeUpd['source'] == 'gitops') {
      _repoMode = 'compose';
      if ((composeUpd['remote_repo']?.toString() ?? '').isNotEmpty) {
        _repoCtrl.text = composeUpd['remote_repo'].toString();
      }
      if ((composeUpd['remote_branch']?.toString() ?? '').isNotEmpty) {
        _branchCtrl.text = composeUpd['remote_branch'].toString();
      }
    }
  }

  Future<void> _loadInitial() async {
    setState(() {
      _loading = true;
      _statusMessage = null;
    });
    try {
      // Phase 1: Instant load (revisions + credentials from local DB — never blocks on remote Git/Registry checks).
      final results = await Future.wait([
        ApiService.fetchStackRevisions(widget.stack.id),
        ApiService.fetchGitCredentials(),
      ]);
      if (!mounted) return;

      final revRes = results[0] as Map<String, dynamic>?;
      final creds = results[1] as List<GitCredentialModel>;

      final revs = ((revRes?['revisions'] as List?) ?? [])
          .map((e) => StackRevisionModel.fromJson(e as Map<String, dynamic>))
          .toList();

      setState(() {
        _currentRev = (revRes?['current_revision'] as num?)?.toInt() ?? 0;
        _latestRev = (revRes?['latest_revision'] as num?)?.toInt() ?? 0;
        _revisions = revs;
        _credentials = creds;
        _loading = false;
        if (!_hasRepoConfigured) {
          _showRepoForm = true;
        }
      });

      if (revs.isNotEmpty) {
        final active = revs.where((r) => r.revisionNumber == _currentRev).firstOrNull ?? revs.first;
        _selectRevision(active);
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _statusMessage = 'Error cargando historial: $e';
        _statusIsError = true;
      });
    }

    // Phase 2: Non-blocking background update check (never traps the dialog on a spinner).
    _checkUpdatesOnly();
  }

  Future<void> _refreshAll() async {
    await _loadInitial();
  }

  Future<void> _checkUpdatesOnly() async {
    if (!mounted) return;
    setState(() => _checkingUpdates = true);
    try {
      final report = await ApiService.fetchStackUpdates(widget.stack.id);
      if (!mounted) return;
      setState(() {
        _updatesReport = report;
        _checkingUpdates = false;
        if (!_hasRepoConfigured && !_hasAnyUpdate) {
          _showRepoForm = true;
        }
      });
      _prefillRepoFormFromReport(report);
    } catch (_) {
      if (!mounted) return;
      setState(() => _checkingUpdates = false);
    }
  }

  Future<void> _selectRevision(StackRevisionModel rev) async {
    setState(() {
      _selectedRev = rev;
      _diffData = null;
    });
    final diffRes = await ApiService.fetchStackRevisionDiff(widget.stack.id, rev.revisionNumber);
    if (!mounted) return;
    setState(() => _diffData = diffRes?['diff'] as Map<String, dynamic>?);
  }

  Future<void> _saveRepoConfig() async {
    final repo = _repoCtrl.text.trim();
    if (repo.isEmpty) {
      setState(() {
        _statusMessage = 'Introduce la URL del repositorio Git.';
        _statusIsError = true;
      });
      return;
    }
    setState(() {
      _acting = true;
      _statusMessage = null;
    });
    try {
      final payload = <String, dynamic>{
        'mode': _repoMode,
        'repo': repo,
        'branch': _branchCtrl.text.trim().isEmpty ? 'main' : _branchCtrl.text.trim(),
        'auth': _selectedAuthAlias,
        if (_repoMode == 'volume') ...{
          'service': _selectedService,
          'host_path': _hostPathCtrl.text.trim(),
          'container_path': _containerPathCtrl.text.trim(),
          'subpath': _subpathCtrl.text.trim(),
        } else ...{
          'compose_path': _composePathCtrl.text.trim().isEmpty ? 'docker-compose.yml' : _composePathCtrl.text.trim(),
        },
      };
      final res = await ApiService.configureStackGit(widget.stack.id, payload);
      if (!mounted) return;
      final ok = (res['_statusCode'] as int? ?? 500) == 200;
      setState(() {
        if (ok) {
          _showRepoForm = false;
          _updatesReport = res['updates'] as Map<String, dynamic>?;
          _statusMessage = 'Repositorio guardado y comprobado correctamente.';
          _statusIsError = false;
        } else {
          _statusMessage = res['error']?.toString() ?? 'No se pudo configurar el repositorio.';
          _statusIsError = true;
        }
      });
      if (ok) {
        widget.onChanged();
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _statusMessage = 'Error guardando repositorio: $e';
        _statusIsError = true;
      });
    } finally {
      if (mounted) setState(() => _acting = false);
    }
  }

  Future<void> _applyUpdate() async {
    setState(() {
      _acting = true;
      _statusMessage = 'Desplegando nueva versión en paralelo con Zero-Downtime...';
      _statusIsError = false;
    });
    bool ok = false;
    try {
      final res = await ApiService.applyStackUpdate(widget.stack.id);
      if (!mounted) return;
      ok = (res['_statusCode'] as int? ?? 500) == 200;
      setState(() {
        _statusMessage = ok
            ? (res['message']?.toString() ?? 'Actualización completada sin caída.')
            : (res['error']?.toString() ?? 'Error al actualizar el stack.');
        _statusIsError = !ok;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _statusMessage = 'Error al actualizar el stack: $e';
        _statusIsError = true;
      });
    } finally {
      if (mounted) setState(() => _acting = false);
    }
    if (ok) {
      widget.onChanged();
      await _refreshAll();
    }
  }

  Future<void> _deployRevision(int targetRev) async {
    if (targetRev == _currentRev) return;
    final isBackward = targetRev < _currentRev;
    setState(() {
      _acting = true;
      _statusMessage = isBackward
          ? 'Realizando rollback a v$targetRev con Zero-Downtime...'
          : 'Realizando rollforward a v$targetRev con Zero-Downtime...';
      _statusIsError = false;
    });
    bool ok = false;
    try {
      final res = isBackward
          ? await ApiService.rollbackStack(widget.stack.id, toRevision: targetRev)
          : await ApiService.rollforwardStack(widget.stack.id, toRevision: targetRev);
      if (!mounted) return;
      ok = (res['_statusCode'] as int? ?? 500) == 200;
      setState(() {
        _statusMessage = ok
            ? (res['message']?.toString() ?? 'Despliegue v$targetRev completado sin caída.')
            : (res['error']?.toString() ?? 'Error al desplegar v$targetRev.');
        _statusIsError = !ok;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _statusMessage = 'Error al desplegar v$targetRev: $e';
        _statusIsError = true;
      });
    } finally {
      if (mounted) setState(() => _acting = false);
    }
    if (ok) {
      widget.onChanged();
      await _refreshAll();
    }
  }

  int? _nearestPreviousRevision() {
    final prev = _revisions
        .where((r) => r.revisionNumber < _currentRev && r.status != 'failed')
        .map((r) => r.revisionNumber)
        .toList()
      ..sort((a, b) => b.compareTo(a));
    return prev.isNotEmpty ? prev.first : null;
  }

  int? _nearestNextRevision() {
    final next = _revisions
        .where((r) => r.revisionNumber > _currentRev && r.status != 'failed')
        .map((r) => r.revisionNumber)
        .toList()
      ..sort();
    return next.isNotEmpty ? next.first : null;
  }

  String _shortSha(String? sha) {
    if (sha == null || sha.isEmpty) return '—';
    return sha.length > 7 ? sha.substring(0, 7) : sha;
  }

  String _formatDate(String raw) {
    if (raw.isEmpty) return '';
    final dt = DateTime.tryParse(raw);
    if (dt == null) return raw;
    final l = dt.toLocal();
    return '${l.year}-${l.month.toString().padLeft(2, '0')}-${l.day.toString().padLeft(2, '0')} '
        '${l.hour.toString().padLeft(2, '0')}:${l.minute.toString().padLeft(2, '0')}';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;
    final borderColor = isDark ? Colors.white12 : Colors.black12;

    return Dialog(
      insetPadding: const EdgeInsets.all(24),
      child: SizedBox(
        width: 1020,
        height: 700,
        child: Column(
          children: [
            _buildHeader(theme, borderColor),
            if (_statusMessage != null) _buildStatusToast(borderColor),
            if (_loading)
              const Expanded(child: Center(child: CircularProgressIndicator()))
            else ...[
              _buildUpdatesOrRepoSection(theme, isDark, borderColor),
              Expanded(
                child: Row(
                  children: [
                    SizedBox(width: 300, child: _buildRevisionList(theme, borderColor)),
                    VerticalDivider(width: 1, color: borderColor),
                    Expanded(child: _buildDetailPanel(theme, isDark, borderColor)),
                  ],
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildHeader(ThemeData theme, Color borderColor) {
    final prevRev = _nearestPreviousRevision();
    final nextRev = _nearestNextRevision();
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 14),
      decoration: BoxDecoration(border: Border(bottom: BorderSide(color: borderColor))),
      child: Row(
        children: [
          const Icon(Icons.history, color: Color(0xFF6366F1), size: 22),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'Despliegues y Actualizaciones · ${widget.stack.name}',
                  style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.bold),
                ),
                Text(
                  _currentRev > 0
                      ? 'Versión activa: v$_currentRev${_latestRev > _currentRev ? ' (última registrada: v$_latestRev)' : ''} · Conmutación sin caída vía Caddy'
                      : 'Sin despliegues registrados aún · Conmutación sin caída vía Caddy',
                  style: theme.textTheme.bodySmall?.copyWith(color: Colors.grey),
                ),
              ],
            ),
          ),
          OutlinedButton.icon(
            onPressed: (_acting || prevRev == null) ? null : () => _deployRevision(prevRev),
            icon: const Icon(Icons.arrow_back, size: 16),
            label: Text(prevRev != null ? 'Rollback v$prevRev' : 'Rollback'),
          ),
          const SizedBox(width: 8),
          OutlinedButton.icon(
            onPressed: (_acting || nextRev == null) ? null : () => _deployRevision(nextRev),
            icon: const Icon(Icons.arrow_forward, size: 16),
            label: Text(nextRev != null ? 'Rollforward v$nextRev' : 'Rollforward'),
          ),
          const SizedBox(width: 8),
          IconButton(
            tooltip: 'Cerrar',
            icon: const Icon(Icons.close),
            onPressed: () => Navigator.of(context).pop(),
          ),
        ],
      ),
    );
  }

  Widget _buildStatusToast(Color borderColor) {
    final color = _statusIsError ? const Color(0xFFEF4444) : const Color(0xFF10B981);
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 8),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.12),
        border: Border(bottom: BorderSide(color: borderColor)),
      ),
      child: Row(
        children: [
          if (_acting)
            const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2))
          else
            Icon(_statusIsError ? Icons.error_outline : Icons.check_circle_outline, size: 16, color: color),
          const SizedBox(width: 8),
          Expanded(child: Text(_statusMessage!, style: TextStyle(fontSize: 12, color: color))),
        ],
      ),
    );
  }

  Widget _buildUpdatesOrRepoSection(ThemeData theme, bool isDark, Color borderColor) {
    if (_showRepoForm) {
      return _buildRepoSetupCard(theme, isDark, borderColor);
    }

    final hasUpdate = _hasAnyUpdate;
    final changes = _summarizeUpdates();
    final accent = hasUpdate ? const Color(0xFF10B981) : const Color(0xFF3B82F6);

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 12),
      decoration: BoxDecoration(
        color: accent.withValues(alpha: 0.08),
        border: Border(bottom: BorderSide(color: borderColor)),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.center,
        children: [
          Icon(
            hasUpdate ? Icons.system_update_alt : Icons.verified_outlined,
            color: accent,
            size: 22,
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  _checkingUpdates
                      ? 'Comprobando actualizaciones en el repositorio...'
                      : hasUpdate
                          ? 'Nueva versión disponible en el repositorio'
                          : 'Al día — no hay nuevas versiones pendientes',
                  style: TextStyle(fontWeight: FontWeight.bold, fontSize: 13, color: accent),
                ),
                const SizedBox(height: 2),
                Text(
                  _checkingUpdates
                      ? 'Mientras tanto puedes consultar el historial o hacer rollback.'
                      : changes.isNotEmpty
                          ? changes.join(' · ')
                          : 'Comprobado en el repositorio configurado.',
                  style: const TextStyle(fontSize: 11.5, color: Colors.grey),
                ),
              ],
            ),
          ),
          TextButton.icon(
            onPressed: (_checkingUpdates || _acting) ? null : _checkUpdatesOnly,
            icon: _checkingUpdates
                ? const SizedBox(width: 13, height: 13, child: CircularProgressIndicator(strokeWidth: 2))
                : const Icon(Icons.refresh, size: 16),
            label: const Text('Comprobar'),
          ),
          TextButton.icon(
            onPressed: _acting ? null : () => setState(() => _showRepoForm = true),
            icon: const Icon(Icons.settings_outlined, size: 16),
            label: const Text('Repositorio'),
          ),
          if (hasUpdate) ...[
            const SizedBox(width: 6),
            ElevatedButton.icon(
              onPressed: _acting ? null : _applyUpdate,
              style: ElevatedButton.styleFrom(
                backgroundColor: const Color(0xFF10B981),
                foregroundColor: Colors.white,
              ),
              icon: _acting
                  ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white))
                  : const Icon(Icons.upgrade, size: 17),
              label: const Text('Actualizar ahora (Zero-Downtime)'),
            ),
          ],
        ],
      ),
    );
  }

  List<String> _summarizeUpdates() {
    final report = _updatesReport;
    if (report == null) return [];
    final out = <String>[];
    final comp = report['compose_update'] as Map<String, dynamic>?;
    if (comp != null && comp['has_update'] == true) {
      out.add('Compose Git: ${_shortSha(comp['current_hash']?.toString())} → ${_shortSha(comp['available_hash']?.toString())}');
    }
    for (final g in ((report['git_volume_updates'] as List?) ?? [])) {
      final m = g as Map<String, dynamic>;
      if (m['has_update'] == true) {
        out.add('Git (${m['service']}): ${_shortSha(m['current_sha']?.toString())} → ${_shortSha(m['remote_sha']?.toString())}');
      } else if ((m['repo']?.toString() ?? '').isNotEmpty) {
        out.add('Git (${m['service']}): ${_shortSha(m['current_sha']?.toString())} (${m['branch'] ?? 'main'})');
      }
    }
    for (final im in ((report['image_updates'] as List?) ?? [])) {
      final m = im as Map<String, dynamic>;
      if (m['has_update'] == true) {
        out.add('Imagen (${m['service']}): nuevo digest disponible');
      }
    }
    return out;
  }

  Widget _buildRepoSetupCard(ThemeData theme, bool isDark, Color borderColor) {
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: isDark ? const Color(0xFF161B22) : const Color(0xFFF6F8FA),
        border: Border(bottom: BorderSide(color: borderColor)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Icon(Icons.link, color: Color(0xFF38BDF8), size: 18),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  _hasRepoConfigured
                      ? 'Configuración del repositorio Git'
                      : 'Conecta un repositorio para habilitar actualizaciones automáticas',
                  style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 13),
                ),
              ),
              if (_hasRepoConfigured)
                TextButton(
                  onPressed: () => setState(() => _showRepoForm = false),
                  child: const Text('Cancelar'),
                ),
            ],
          ),
          const SizedBox(height: 6),
          const Text(
            'Cuando haya un nuevo commit o imagen, podrás actualizar y hacer rollback con Zero-Downtime (Caddy + healthcheck del Compose).',
            style: TextStyle(fontSize: 11.5, color: Colors.grey),
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 10,
            runSpacing: 10,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              SegmentedButton<String>(
                segments: const [
                  ButtonSegment(value: 'volume', label: Text('Volumen Git'), icon: Icon(Icons.folder_outlined, size: 15)),
                  ButtonSegment(value: 'compose', label: Text('Compose Git'), icon: Icon(Icons.description_outlined, size: 15)),
                ],
                selected: {_repoMode},
                onSelectionChanged: (s) => setState(() => _repoMode = s.first),
                style: SegmentedButton.styleFrom(visualDensity: VisualDensity.compact),
              ),
              SizedBox(
                width: 320,
                child: TextField(
                  controller: _repoCtrl,
                  decoration: const InputDecoration(
                    labelText: 'URL o ruta del repositorio Git *',
                    hintText: 'https://github.com/org/repo.git',
                    isDense: true,
                    border: OutlineInputBorder(),
                  ),
                ),
              ),
              SizedBox(
                width: 120,
                child: TextField(
                  controller: _branchCtrl,
                  decoration: const InputDecoration(
                    labelText: 'Rama',
                    isDense: true,
                    border: OutlineInputBorder(),
                  ),
                ),
              ),
              if (_credentials.isNotEmpty)
                SizedBox(
                  width: 180,
                  child: DropdownButtonFormField<String>(
                    value: _selectedAuthAlias,
                    isDense: true,
                    decoration: const InputDecoration(
                      labelText: 'Credencial',
                      border: OutlineInputBorder(),
                    ),
                    items: [
                      const DropdownMenuItem(value: '', child: Text('Público / Sin auth')),
                      ..._credentials.map((c) => DropdownMenuItem(value: c.name, child: Text(c.name))),
                    ],
                    onChanged: (v) => setState(() => _selectedAuthAlias = v ?? ''),
                  ),
                ),
            ],
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 10,
            runSpacing: 10,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (_repoMode == 'volume') ...[
                if (_serviceNames.isNotEmpty)
                  SizedBox(
                    width: 150,
                    child: DropdownButtonFormField<String>(
                      value: _serviceNames.contains(_selectedService) ? _selectedService : _serviceNames.first,
                      isDense: true,
                      decoration: const InputDecoration(
                        labelText: 'Servicio',
                        border: OutlineInputBorder(),
                      ),
                      items: _serviceNames.map((n) => DropdownMenuItem(value: n, child: Text(n))).toList(),
                      onChanged: (v) => setState(() => _selectedService = v ?? ''),
                    ),
                  ),
                SizedBox(
                  width: 240,
                  child: TextField(
                    controller: _hostPathCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Ruta en host',
                      isDense: true,
                      border: OutlineInputBorder(),
                    ),
                  ),
                ),
                SizedBox(
                  width: 210,
                  child: TextField(
                    controller: _containerPathCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Ruta en contenedor',
                      hintText: '/usr/share/nginx/html',
                      isDense: true,
                      border: OutlineInputBorder(),
                    ),
                  ),
                ),
                SizedBox(
                  width: 130,
                  child: TextField(
                    controller: _subpathCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Subcarpeta',
                      isDense: true,
                      border: OutlineInputBorder(),
                    ),
                  ),
                ),
              ] else
                SizedBox(
                  width: 260,
                  child: TextField(
                    controller: _composePathCtrl,
                    decoration: const InputDecoration(
                      labelText: 'Ruta del docker-compose.yml',
                      isDense: true,
                      border: OutlineInputBorder(),
                    ),
                  ),
                ),
              ElevatedButton.icon(
                onPressed: _acting ? null : _saveRepoConfig,
                style: ElevatedButton.styleFrom(
                  backgroundColor: const Color(0xFF6366F1),
                  foregroundColor: Colors.white,
                ),
                icon: _acting
                    ? const SizedBox(width: 14, height: 14, child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white))
                    : const Icon(Icons.save_outlined, size: 16),
                label: const Text('Guardar y comprobar'),
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildRevisionList(ThemeData theme, Color borderColor) {
    if (_revisions.isEmpty) {
      return const Center(
        child: Padding(
          padding: EdgeInsets.all(20),
          child: Text(
            'Todavía no hay despliegues registrados para este stack.',
            textAlign: TextAlign.center,
            style: TextStyle(color: Colors.grey, fontSize: 12),
          ),
        ),
      );
    }

    return ListView.separated(
      itemCount: _revisions.length,
      separatorBuilder: (_, _) => Divider(height: 1, color: borderColor),
      itemBuilder: (context, idx) {
        final rev = _revisions[idx];
        final isActive = rev.revisionNumber == _currentRev;
        final isFailed = rev.status == 'failed';
        final isSelected = _selectedRev?.id == rev.id;

        final badgeText = isActive ? 'ACTIVA' : (isFailed ? 'FALLIDA' : 'ANTERIOR');
        final badgeColor = isActive
            ? const Color(0xFF10B981)
            : (isFailed ? const Color(0xFFEF4444) : Colors.grey);

        final firstGit = rev.gitSnapshots.isNotEmpty ? rev.gitSnapshots.first : null;
        final firstImg = rev.imageDigests.isNotEmpty ? rev.imageDigests.values.first : '';

        return ListTile(
          selected: isSelected,
          selectedTileColor: const Color(0xFF6366F1).withValues(alpha: 0.12),
          onTap: () => _selectRevision(rev),
          title: Row(
            children: [
              Text('v${rev.revisionNumber}', style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 14)),
              const SizedBox(width: 8),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                decoration: BoxDecoration(
                  color: badgeColor.withValues(alpha: 0.16),
                  borderRadius: BorderRadius.circular(4),
                  border: Border.all(color: badgeColor.withValues(alpha: 0.5)),
                ),
                child: Text(badgeText, style: TextStyle(fontSize: 9, fontWeight: FontWeight.bold, color: badgeColor)),
              ),
            ],
          ),
          subtitle: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const SizedBox(height: 3),
              if (firstGit != null)
                Text(
                  '${_shortSha(firstGit.commitSha)}${firstGit.commitMsg.isNotEmpty ? ' · ${firstGit.commitMsg}' : ''}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(fontSize: 11),
                )
              else if (firstImg.isNotEmpty)
                Text(
                  firstImg.split('@').first,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(fontSize: 11),
                ),
              Text(
                '${_formatDate(rev.createdAt)} · ${rev.actor}',
                style: const TextStyle(fontSize: 10.5, color: Colors.grey),
              ),
            ],
          ),
        );
      },
    );
  }

  Widget _buildDetailPanel(ThemeData theme, bool isDark, Color borderColor) {
    final rev = _selectedRev;
    if (rev == null) {
      return const Center(child: Text('Selecciona un despliegue para ver los detalles.', style: TextStyle(color: Colors.grey)));
    }

    final isActive = rev.revisionNumber == _currentRev;
    final imgChanges = (_diffData?['image_changes'] as List?) ?? [];
    final gitChanges = (_diffData?['git_changes'] as List?) ?? [];
    final yamlDiff = (_diffData?['yaml_diff'] as List?) ?? [];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          padding: const EdgeInsets.all(14),
          decoration: BoxDecoration(border: Border(bottom: BorderSide(color: borderColor))),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'Despliegue v${rev.revisionNumber}${isActive ? ' (Versión actual)' : ''}',
                      style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 14),
                    ),
                    if (rev.changeNote.isNotEmpty)
                      Text(rev.changeNote, style: const TextStyle(fontSize: 11.5, color: Colors.grey)),
                  ],
                ),
              ),
              if (!isActive)
                ElevatedButton.icon(
                  onPressed: _acting ? null : () => _deployRevision(rev.revisionNumber),
                  style: ElevatedButton.styleFrom(
                    backgroundColor: const Color(0xFF6366F1),
                    foregroundColor: Colors.white,
                  ),
                  icon: Icon(rev.revisionNumber < _currentRev ? Icons.undo : Icons.redo, size: 16),
                  label: Text('Desplegar v${rev.revisionNumber} (Zero-Downtime)'),
                ),
            ],
          ),
        ),
        if (!isActive)
          Container(
            width: double.infinity,
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 7),
            color: const Color(0xFF6366F1).withValues(alpha: 0.06),
            child: const Text(
              'Los nuevos contenedores arrancarán en paralelo; si el healthcheck pasa, Caddy conmutará el tráfico sin caída y eliminará los contenedores anteriores.',
              style: TextStyle(fontSize: 11, color: Colors.grey),
            ),
          ),
        Expanded(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(14),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (gitChanges.isNotEmpty) ...[
                  const Text('Cambios en repositorio Git', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12)),
                  const SizedBox(height: 6),
                  ...gitChanges.map((g) {
                    final m = g as Map<String, dynamic>;
                    return Container(
                      margin: const EdgeInsets.only(bottom: 6),
                      padding: const EdgeInsets.all(8),
                      decoration: BoxDecoration(
                        color: const Color(0xFF38BDF8).withValues(alpha: 0.08),
                        borderRadius: BorderRadius.circular(6),
                        border: Border.all(color: const Color(0xFF38BDF8).withValues(alpha: 0.3)),
                      ),
                      child: Text(
                        '${m['service']} (${m['path']}): ${_shortSha(m['from_sha']?.toString())} → ${_shortSha(m['to_sha']?.toString())}'
                        '${(m['to_msg']?.toString() ?? '').isNotEmpty ? ' · ${m['to_msg']}' : ''}',
                        style: const TextStyle(fontFamily: 'Courier New', fontSize: 11),
                      ),
                    );
                  }),
                  const SizedBox(height: 12),
                ],
                if (imgChanges.isNotEmpty) ...[
                  const Text('Cambios de imagen', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12)),
                  const SizedBox(height: 6),
                  ...imgChanges.map((im) {
                    final m = im as Map<String, dynamic>;
                    return Container(
                      margin: const EdgeInsets.only(bottom: 6),
                      padding: const EdgeInsets.all(8),
                      decoration: BoxDecoration(
                        color: const Color(0xFFF59E0B).withValues(alpha: 0.08),
                        borderRadius: BorderRadius.circular(6),
                        border: Border.all(color: const Color(0xFFF59E0B).withValues(alpha: 0.3)),
                      ),
                      child: Text(
                        '${m['service']}: ${m['from_image']} → ${m['to_image']}',
                        style: const TextStyle(fontFamily: 'Courier New', fontSize: 11),
                      ),
                    );
                  }),
                  const SizedBox(height: 12),
                ],
                const Text('Diferencias YAML (respecto a la versión activa)', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 12)),
                const SizedBox(height: 6),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: isDark ? const Color(0xFF0D1117) : const Color(0xFFF6F8FA),
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: borderColor),
                  ),
                  child: yamlDiff.isEmpty
                      ? SelectableText(
                          rev.composeRaw,
                          style: const TextStyle(fontFamily: 'Courier New', fontSize: 11.5),
                        )
                      : Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: yamlDiff.map((line) {
                            final m = line as Map<String, dynamic>;
                            final type = m['type']?.toString() ?? 'context';
                            final content = m['content']?.toString() ?? '';
                            final prefix = type == 'added' ? '+ ' : (type == 'removed' ? '- ' : '  ');
                            final bg = type == 'added'
                                ? const Color(0xFF10B981).withValues(alpha: 0.16)
                                : type == 'removed'
                                    ? const Color(0xFFEF4444).withValues(alpha: 0.16)
                                    : Colors.transparent;
                            final fg = type == 'added'
                                ? const Color(0xFF10B981)
                                : type == 'removed'
                                    ? const Color(0xFFEF4444)
                                    : (isDark ? Colors.white70 : Colors.black87);
                            return Container(
                              width: double.infinity,
                              color: bg,
                              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
                              child: SelectableText(
                                '$prefix$content',
                                style: TextStyle(fontFamily: 'Courier New', fontSize: 11.5, color: fg),
                              ),
                            );
                          }).toList(),
                        ),
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}
