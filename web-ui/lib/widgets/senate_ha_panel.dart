import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';

/// Live Senate (Embedded HashiCorp Raft HA) quorum and voter control panel.
/// Displayed inside CenturionsPage ONLY when the HA module is enabled.
class SenateHAPanel extends StatefulWidget {
  final DashboardState state;
  final VoidCallback onRefresh;

  const SenateHAPanel({
    super.key,
    required this.state,
    required this.onRefresh,
  });

  @override
  State<SenateHAPanel> createState() => _SenateHAPanelState();
}

class _SenateHAPanelState extends State<SenateHAPanel> {
  HAStatusModel? _status;
  bool _loading = true;
  bool _busy = false;

  bool get _isAdmin =>
      widget.state.currentUser == null ||
      widget.state.currentUser!.role.toLowerCase() == 'admin';

  @override
  void initState() {
    super.initState();
    _loadStatus();
  }

  Future<void> _loadStatus() async {
    try {
      final st = await ApiService.fetchHAStatus();
      if (!mounted) return;
      setState(() {
        _status = st;
        _loading = false;
      });
    } catch (_) {
      if (mounted) setState(() => _loading = false);
    }
  }

  Future<void> _runAction(Future<HAStatusModel> Function() op, String successMsg) async {
    setState(() => _busy = true);
    try {
      final st = await op();
      if (!mounted) return;
      setState(() => _status = st);
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(successMsg), backgroundColor: const Color(0xFF10B981)),
      );
      widget.onRefresh();
    } catch (e) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('Error: ${e.toString().replaceFirst('Exception: ', '')}'),
          backgroundColor: Colors.redAccent,
        ),
      );
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _showAddPeerDialog() async {
    final idCtrl = TextEditingController();
    final addrCtrl = TextEditingController();
    final added = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Add Raft Voter Peer'),
        content: SizedBox(
          width: 400,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              TextField(
                controller: idCtrl,
                decoration: const InputDecoration(
                  labelText: 'Node ID',
                  hintText: 'manager-2',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 12),
              TextField(
                controller: addrCtrl,
                decoration: const InputDecoration(
                  labelText: 'Raft Address',
                  hintText: '192.168.1.11:4003',
                  border: OutlineInputBorder(),
                ),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Add Voter')),
        ],
      ),
    );
    if (added == true && idCtrl.text.trim().isNotEmpty && addrCtrl.text.trim().isNotEmpty) {
      await _runAction(
        () => ApiService.joinHAPeer(idCtrl.text.trim(), addrCtrl.text.trim()),
        'Added Raft voter ${idCtrl.text.trim()}.',
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;
    final st = _status;
    final role = st?.role ?? widget.state.modules.haRole;
    final running = st?.running ?? widget.state.modules.haRunning;
    final healthy = st?.quorumHealthy ?? false;
    final accent = running && healthy ? const Color(0xFF10B981) : Colors.orange;

    return Card(
      margin: const EdgeInsets.only(bottom: 16),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Container(
                  padding: const EdgeInsets.all(8),
                  decoration: BoxDecoration(
                    color: accent.withValues(alpha: 0.14),
                    borderRadius: BorderRadius.circular(8),
                  ),
                  child: Icon(Icons.account_balance, color: accent, size: 20),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          const Text(
                            'The Senate — Embedded Raft HA (:4003)',
                            style: TextStyle(fontWeight: FontWeight.bold, fontSize: 14.5),
                          ),
                          const SizedBox(width: 8),
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                            decoration: BoxDecoration(
                              color: accent.withValues(alpha: 0.16),
                              borderRadius: BorderRadius.circular(6),
                            ),
                            child: Text(
                              role.toUpperCase(),
                              style: TextStyle(fontSize: 10, fontWeight: FontWeight.w800, color: accent),
                            ),
                          ),
                        ],
                      ),
                      const SizedBox(height: 2),
                      Text(
                        _loading && st == null
                            ? 'Loading Raft quorum state...'
                            : 'Leader: ${st?.leaderId.isNotEmpty == true ? st!.leaderId : '-'} (${st?.leaderAddr ?? '-'})'
                                '  ·  Term: ${st?.term ?? 0}'
                                '  ·  Commit/Applied: ${st?.commitIndex ?? 0}/${st?.appliedIndex ?? 0}'
                                '  ·  Voters: ${st?.peers.length ?? 0}',
                        style: TextStyle(
                          fontSize: 11.5,
                          color: theme.colorScheme.onSurface.withValues(alpha: 0.7),
                        ),
                      ),
                    ],
                  ),
                ),
                Wrap(
                  spacing: 6,
                  children: [
                    IconButton(
                      tooltip: 'Refresh Raft status',
                      icon: const Icon(Icons.refresh, size: 18),
                      onPressed: _loadStatus,
                    ),
                    if (_isAdmin) ...[
                      OutlinedButton.icon(
                        icon: const Icon(Icons.person_add_alt, size: 15),
                        label: const Text('Add Voter'),
                        onPressed: _busy ? null : _showAddPeerDialog,
                      ),
                      OutlinedButton.icon(
                        icon: const Icon(Icons.camera_alt_outlined, size: 15),
                        label: const Text('Snapshot'),
                        onPressed: _busy
                            ? null
                            : () => _runAction(ApiService.triggerHASnapshot, 'Raft SQLite snapshot created.'),
                      ),
                      OutlinedButton.icon(
                        icon: const Icon(Icons.swap_horiz, size: 15),
                        label: const Text('Failover'),
                        onPressed: _busy
                            ? null
                            : () => _runAction(ApiService.triggerHAFailover, 'Controlled leadership transfer triggered.'),
                      ),
                      FilledButton.tonalIcon(
                        style: FilledButton.styleFrom(foregroundColor: Colors.redAccent),
                        icon: const Icon(Icons.restart_alt, size: 15),
                        label: const Text('Recover Single'),
                        onPressed: _busy
                            ? null
                            : () async {
                                final ok = await showDialog<bool>(
                                  context: context,
                                  builder: (ctx) => AlertDialog(
                                    title: const Text('Emergency Single-Node Recovery'),
                                    content: const Text(
                                      'Use only if quorum is permanently lost. Clears local Raft log and re-bootstraps this Manager as a single-node Leader.',
                                    ),
                                    actions: [
                                      TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
                                      FilledButton(
                                        style: FilledButton.styleFrom(backgroundColor: Colors.redAccent),
                                        onPressed: () => Navigator.pop(ctx, true),
                                        child: const Text('Recover'),
                                      ),
                                    ],
                                  ),
                                );
                                if (ok == true) {
                                  await _runAction(ApiService.recoverHASingle, 'Single-node Raft quorum recovered.');
                                }
                              },
                      ),
                    ],
                  ],
                ),
              ],
            ),
            if (st != null && st.warning.isNotEmpty) ...[
              const SizedBox(height: 10),
              Container(
                width: double.infinity,
                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
                decoration: BoxDecoration(
                  color: Colors.amber.withValues(alpha: isDark ? 0.14 : 0.1),
                  borderRadius: BorderRadius.circular(8),
                  border: Border.all(color: Colors.amber.withValues(alpha: 0.4)),
                ),
                child: Row(
                  children: [
                    const Icon(Icons.info_outline, size: 16, color: Colors.amber),
                    const SizedBox(width: 8),
                    Expanded(child: Text(st.warning, style: const TextStyle(fontSize: 11.5))),
                  ],
                ),
              ),
            ],
            if (st != null && st.peers.isNotEmpty) ...[
              const SizedBox(height: 10),
              Wrap(
                spacing: 8,
                runSpacing: 8,
                children: st.peers.map((p) {
                  return Chip(
                    avatar: Icon(
                      p.isLeader ? Icons.workspace_premium : Icons.dns_outlined,
                      size: 16,
                      color: p.isLeader ? const Color(0xFF10B981) : Colors.blueAccent,
                    ),
                    label: Text('${p.id} · ${p.address} (${p.suffrage})', style: const TextStyle(fontSize: 11.5)),
                    onDeleted: (_isAdmin && st.peers.length > 1)
                        ? () => _runAction(() => ApiService.demoteHANode(p.id), 'Demoted ${p.id} from Raft quorum.')
                        : null,
                    deleteIcon: const Icon(Icons.remove_circle_outline, size: 16),
                  );
                }).toList(),
              ),
            ],
          ],
        ),
      ),
    );
  }
}
