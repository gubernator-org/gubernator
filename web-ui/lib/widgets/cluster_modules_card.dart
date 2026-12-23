import 'dart:html' as html;
import 'package:flutter/material.dart';
import '../models/models.dart';
import '../services/api_service.dart';

/// Optional Enterprise Cluster Modules panel shown on Overview.
/// All modules default to OFF and can be toggled on/off by cluster administrators.
class ClusterModulesCard extends StatefulWidget {
  final DashboardState state;
  final VoidCallback onRefresh;
  final VoidCallback? onOpenSecrets;
  final VoidCallback? onOpenCompliance;
  final VoidCallback? onOpenHA;

  const ClusterModulesCard({
    super.key,
    required this.state,
    required this.onRefresh,
    this.onOpenSecrets,
    this.onOpenCompliance,
    this.onOpenHA,
  });

  @override
  State<ClusterModulesCard> createState() => _ClusterModulesCardState();
}

class _ClusterModulesCardState extends State<ClusterModulesCard> {
  final Set<String> _busyModules = {};

  bool get _isAdmin =>
      widget.state.currentUser == null ||
      widget.state.currentUser!.role.toLowerCase() == 'admin';

  Future<void> _toggle(String moduleId, bool nextValue, String title) async {
    if (_busyModules.contains(moduleId)) return;
    setState(() => _busyModules.add(moduleId));
    try {
      await ApiService.toggleClusterModule(moduleId, nextValue);
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            nextValue ? '$title activado correctamente.' : '$title desactivado.',
          ),
          backgroundColor: nextValue ? const Color(0xFF10B981) : null,
        ),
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
      if (mounted) setState(() => _busyModules.remove(moduleId));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final isDark = theme.brightness == Brightness.dark;
    final m = widget.state.modules;
    final activeCount = (m.secretsEnabled ? 1 : 0) +
        (m.compliancePackEnabled ? 1 : 0) +
        (m.haEnabled ? 1 : 0);
    final nodeCount = m.nodeCount > 0 ? m.nodeCount : widget.state.nodes.length;
    final haEligible = nodeCount >= 2;
    final haRecommended = nodeCount >= 3;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(Icons.extension_outlined, size: 20, color: theme.colorScheme.primary),
                const SizedBox(width: 8),
                Text(
                  'Enterprise Cluster Modules',
                  style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700),
                ),
                const SizedBox(width: 10),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                  decoration: BoxDecoration(
                    color: (activeCount > 0 ? const Color(0xFF10B981) : Colors.grey)
                        .withValues(alpha: 0.14),
                    borderRadius: BorderRadius.circular(10),
                  ),
                  child: Text(
                    '$activeCount/3 active',
                    style: TextStyle(
                      fontSize: 11,
                      fontWeight: FontWeight.w700,
                      color: activeCount > 0 ? const Color(0xFF10B981) : Colors.grey,
                    ),
                  ),
                ),
                const Spacer(),
                TextButton.icon(
                  onPressed: () => html.window.open(
                    'https://github.com/gubernator-org/gubernator/releases',
                    '_blank',
                  ),
                  icon: const Icon(Icons.history, size: 15),
                  label: const Text('Releases & Changelog'),
                ),
              ],
            ),
            const SizedBox(height: 4),
            Text(
              'Desactivados por defecto. Activa únicamente los subsistemas que necesites en tu clúster.',
              style: TextStyle(
                fontSize: 12,
                color: theme.colorScheme.onSurface.withValues(alpha: 0.6),
              ),
            ),
            const SizedBox(height: 16),
            LayoutBuilder(
              builder: (context, constraints) {
                final cards = [
                  _buildModuleTile(
                    theme: theme,
                    isDark: isDark,
                    moduleId: 'secrets',
                    icon: Icons.enhanced_encryption_outlined,
                    accent: const Color(0xFF10B981),
                    title: 'The Praetorian Guard',
                    subtitle: 'Secret Management · OpenBao',
                    description:
                        'Despliega OpenBao en gbnt-net con DNS (${m.vaultDns}) e inyección cifrada en Compose / Compose Studio sin contraseñas en texto plano.',
                    enabled: m.secretsEnabled,
                    canToggle: _isAdmin,
                    disabledReason: _isAdmin ? null : 'Solo administradores',
                    badges: [
                      _MiniBadge(
                        label: m.secretsEnabled
                            ? (m.vaultRunning ? 'OpenBao ONLINE' : 'OpenBao detenido')
                            : 'OFF por defecto',
                        color: m.secretsEnabled
                            ? (m.vaultRunning ? const Color(0xFF10B981) : Colors.orange)
                            : Colors.grey,
                      ),
                      if (m.secretsEnabled)
                        _MiniBadge(
                          label: '${m.secretCount} secretos',
                          color: Colors.blueAccent,
                        ),
                      _MiniBadge(
                        label: 'DNS: ${m.vaultDns}',
                        color: Colors.teal,
                      ),
                    ],
                    actions: m.secretsEnabled
                        ? [
                            if (widget.onOpenSecrets != null)
                              FilledButton.tonalIcon(
                                onPressed: widget.onOpenSecrets,
                                icon: const Icon(Icons.vpn_key_outlined, size: 15),
                                label: const Text('Manage Secrets'),
                              ),
                            OutlinedButton.icon(
                              onPressed: () => html.window.open(m.vaultUrl, '_blank'),
                              icon: const Icon(Icons.open_in_new, size: 14),
                              label: const Text('OpenBao UI'),
                            ),
                          ]
                        : null,
                  ),
                  _buildModuleTile(
                    theme: theme,
                    isDark: isDark,
                    moduleId: 'compliance_pack',
                    icon: Icons.verified_user_outlined,
                    accent: const Color(0xFF8B5CF6),
                    title: 'Extended Compliance Pack',
                    subtitle: 'PCI-DSS v4.0 · SOC 2 · 1-Click Remediator',
                    description:
                        'Añade auditorías PCI-DSS v4.0, SOC 2 Type II y auto-remediación 1-click extendida a todos los estándares de cumplimiento.',
                    enabled: m.compliancePackEnabled,
                    canToggle: _isAdmin,
                    disabledReason: _isAdmin ? null : 'Solo administradores',
                    badges: [
                      _MiniBadge(
                        label: m.compliancePackEnabled ? 'ACTIVO' : 'OFF por defecto',
                        color: m.compliancePackEnabled ? const Color(0xFF8B5CF6) : Colors.grey,
                      ),
                      const _MiniBadge(
                        label: 'PCI-DSS v4.0 + SOC 2 + 1-Click',
                        color: Colors.deepPurpleAccent,
                      ),
                    ],
                    actions: m.compliancePackEnabled && widget.onOpenCompliance != null
                        ? [
                            FilledButton.tonalIcon(
                              onPressed: widget.onOpenCompliance,
                              icon: const Icon(Icons.verified_user_outlined, size: 15),
                              label: const Text('Compliance Hub'),
                            ),
                          ]
                        : null,
                  ),
                  _buildModuleTile(
                    theme: theme,
                    isDark: isDark,
                    moduleId: 'ha',
                    icon: Icons.account_balance_outlined,
                    accent: const Color(0xFF3B82F6),
                    title: 'High Availability (The Senate)',
                    subtitle: 'Embedded Raft · Multi-Manager SQLite',
                    description:
                        'Elimina el punto único de fallo (SPOF) replicando SQLite sobre Raft embebido en puro Go (:4003). Requiere mínimo 2 hosts (3 recomendados).',
                    enabled: m.haEnabled,
                    canToggle: _isAdmin && (m.haEnabled || haEligible),
                    disabledReason: !_isAdmin
                        ? 'Solo administradores'
                        : (!haEligible
                            ? 'Mín. 2 hosts requeridos ($nodeCount actual)'
                            : null),
                    badges: [
                      _MiniBadge(
                        label: '$nodeCount hosts activos',
                        color: haRecommended
                            ? const Color(0xFF10B981)
                            : (haEligible ? Colors.orange : Colors.redAccent),
                      ),
                      _MiniBadge(
                        label: !haEligible
                            ? 'Mín. 2 hosts · 3 rec.'
                            : (haRecommended ? 'Quórum Raft óptimo' : 'Mín. ok · 3 rec.'),
                        color: haRecommended
                            ? const Color(0xFF10B981)
                            : (haEligible ? Colors.orange : Colors.redAccent),
                      ),
                      _MiniBadge(
                        label: m.haEnabled
                            ? (m.haRunning ? 'Raft ${m.haRole}' : 'Raft detenido')
                            : 'Embedded Raft :4003',
                        color: m.haEnabled
                            ? (m.haRunning ? const Color(0xFF10B981) : Colors.orange)
                            : Colors.blueAccent,
                      ),
                    ],
                    actions: m.haEnabled && widget.onOpenHA != null
                        ? [
                            FilledButton.tonalIcon(
                              onPressed: widget.onOpenHA,
                              icon: const Icon(Icons.account_balance_outlined, size: 15),
                              label: const Text('Senate Quorum'),
                            ),
                          ]
                        : null,
                  ),
                ];

                if (constraints.maxWidth >= 980) {
                  return IntrinsicHeight(
                    child: Row(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        for (int i = 0; i < cards.length; i++) ...[
                          Expanded(child: cards[i]),
                          if (i < cards.length - 1) const SizedBox(width: 12),
                        ],
                      ],
                    ),
                  );
                }
                return Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    for (int i = 0; i < cards.length; i++) ...[
                      cards[i],
                      if (i < cards.length - 1) const SizedBox(height: 12),
                    ],
                  ],
                );
              },
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildModuleTile({
    required ThemeData theme,
    required bool isDark,
    required String moduleId,
    required IconData icon,
    required Color accent,
    required String title,
    required String subtitle,
    required String description,
    required bool enabled,
    required bool canToggle,
    String? disabledReason,
    required List<Widget> badges,
    List<Widget>? actions,
  }) {
    final busy = _busyModules.contains(moduleId);

    return Container(
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: isDark ? const Color(0xFF161A22) : const Color(0xFFF8FAFC),
        borderRadius: BorderRadius.circular(12),
        border: Border.all(
          color: enabled
              ? accent.withValues(alpha: 0.45)
              : theme.dividerColor.withValues(alpha: 0.7),
          width: enabled ? 1.5 : 1,
        ),
      ),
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
                child: Icon(icon, size: 20, color: accent),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: const TextStyle(fontWeight: FontWeight.w700, fontSize: 13.5),
                      overflow: TextOverflow.ellipsis,
                    ),
                    Text(
                      subtitle,
                      style: TextStyle(
                        fontSize: 11,
                        color: theme.colorScheme.onSurface.withValues(alpha: 0.55),
                      ),
                      overflow: TextOverflow.ellipsis,
                    ),
                  ],
                ),
              ),
              if (busy)
                const SizedBox(
                  width: 22,
                  height: 22,
                  child: CircularProgressIndicator(strokeWidth: 2),
                )
              else
                Tooltip(
                  message: disabledReason ?? (enabled ? 'Desactivar módulo' : 'Activar módulo'),
                  child: Switch(
                    value: enabled,
                    activeThumbColor: accent,
                    onChanged: canToggle ? (val) => _toggle(moduleId, val, title) : null,
                  ),
                ),
            ],
          ),
          const SizedBox(height: 10),
          Text(
            description,
            style: TextStyle(
              fontSize: 12,
              height: 1.35,
              color: theme.colorScheme.onSurface.withValues(alpha: 0.75),
            ),
          ),
          const SizedBox(height: 10),
          Wrap(
            spacing: 6,
            runSpacing: 6,
            children: badges,
          ),
          if (actions != null && actions.isNotEmpty) ...[
            const SizedBox(height: 12),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: actions,
            ),
          ],
        ],
      ),
    );
  }
}

class _MiniBadge extends StatelessWidget {
  final String label;
  final Color color;

  const _MiniBadge({required this.label, required this.color});

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: color.withValues(alpha: 0.3)),
      ),
      child: Text(
        label,
        style: TextStyle(fontSize: 10.5, fontWeight: FontWeight.w600, color: color),
      ),
    );
  }
}
