import 'package:flutter/material.dart';
import '../theme/theme.dart';
import '../utils/runtime_capabilities.dart';

/// Displays the official runtime icon for Docker (blue) or Unikernel (orange).
class RuntimeIcon extends StatelessWidget {
  final String runtime;
  final double size;
  final bool muted;

  const RuntimeIcon({
    super.key,
    required this.runtime,
    this.size = 20,
    this.muted = false,
  });

  @override
  Widget build(BuildContext context) {
    final norm = RuntimeCapabilities.normalize(runtime);
    final isUk = norm == 'unikernel';
    final assetPath = isUk
        ? 'assets/images/runtime_unikernel.png'
        : 'assets/images/runtime_docker.png';

    Widget img = ClipRRect(
      borderRadius: BorderRadius.circular(size * 0.22),
      child: Image.asset(
        assetPath,
        width: size,
        height: size,
        fit: BoxFit.cover,
        errorBuilder: (ctx, err, stack) => Container(
          width: size,
          height: size,
          decoration: BoxDecoration(
            color: isUk ? const Color(0xFFFF5500) : const Color(0xFF5673FF),
            borderRadius: BorderRadius.circular(size * 0.22),
          ),
          child: Icon(
            isUk ? Icons.memory : Icons.directions_boat,
            size: size * 0.65,
            color: Colors.black,
          ),
        ),
      ),
    );

    if (muted) {
      img = Opacity(opacity: 0.32, child: img);
    }
    return img;
  }
}

/// Visual badge displaying Docker (blue), Unikernel (orange), or Hybrid (both icons).
class RuntimeBadge extends StatelessWidget {
  final String runtime;
  final bool showLabel;
  final bool compact;
  final double iconSize;

  const RuntimeBadge({
    super.key,
    required this.runtime,
    this.showLabel = true,
    this.compact = false,
    this.iconSize = 18,
  });

  @override
  Widget build(BuildContext context) {
    final norm = RuntimeCapabilities.normalize(runtime);
    final isUk = norm == 'unikernel';
    final isHybrid = norm == 'hybrid';

    final Color accentColor = isHybrid
        ? const Color(0xFFA855F7)
        : (isUk ? const Color(0xFFF97316) : const Color(0xFF3B82F6));
    final String labelText = isHybrid
        ? 'HYBRID'
        : (isUk ? 'UNIKERNEL' : 'DOCKER');
    final String tooltipText = isHybrid
        ? 'Hybrid Stack: Docker Containers + Unikernel MicroVMs'
        : (isUk
            ? 'Unikernel MicroVM Runtime (Kraft / QEMU)'
            : 'Docker Container Runtime');

    final effectiveIconSize = compact ? 16.0 : iconSize;

    return Tooltip(
      message: tooltipText,
      child: Container(
        padding: EdgeInsets.symmetric(
          horizontal: compact ? 6 : 8,
          vertical: compact ? 2 : 3,
        ),
        decoration: BoxDecoration(
          color: accentColor.withValues(alpha: 0.12),
          borderRadius: BorderRadius.circular(6),
          border: Border.all(color: accentColor.withValues(alpha: 0.4)),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (isHybrid) ...[
              RuntimeIcon(runtime: 'docker', size: effectiveIconSize),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 2.5),
                child: Text(
                  '+',
                  style: TextStyle(
                    fontSize: compact ? 11 : 12.5,
                    fontWeight: FontWeight.w900,
                    height: 1,
                    color: accentColor,
                  ),
                ),
              ),
              RuntimeIcon(runtime: 'unikernel', size: effectiveIconSize),
            ] else
              RuntimeIcon(runtime: norm, size: effectiveIconSize),
            if (showLabel) ...[
              const SizedBox(width: 6),
              Text(
                labelText,
                style: TextStyle(
                  fontSize: compact ? 10 : 10.5,
                  fontWeight: FontWeight.w700,
                  letterSpacing: 0.4,
                  color: accentColor,
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

/// A colored badge showing the status of a node, task, or role.
class StatusBadge extends StatelessWidget {
  final String label;

  const StatusBadge({super.key, required this.label});

  @override
  Widget build(BuildContext context) {
    final brightness = Theme.of(context).brightness;
    final color = GubernatorTheme.statusColor(label);
    final bgColor = GubernatorTheme.statusBgColor(label, brightness);

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      decoration: BoxDecoration(
        color: bgColor,
        borderRadius: BorderRadius.circular(99),
      ),
      child: Text(
        label.toUpperCase(),
        style: TextStyle(
          color: color,
          fontSize: 11,
          fontWeight: FontWeight.w700,
          letterSpacing: 0.5,
        ),
      ),
    );
  }
}

/// A stat card showing a metric value with a label.
class StatCard extends StatelessWidget {
  final String label;
  final String value;
  final IconData icon;
  final Color? valueColor;
  final Widget? trailing;

  const StatCard({
    super.key,
    required this.label,
    required this.value,
    required this.icon,
    this.valueColor,
    this.trailing,
  });

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(icon, size: 18,
                    color: theme.colorScheme.onSurface.withValues(alpha: 0.5)),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(label,
                      overflow: TextOverflow.ellipsis,
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: theme.colorScheme.onSurface.withValues(alpha: 0.6),
                        fontWeight: FontWeight.w600,
                      )),
                ),
                ?trailing,
              ],
            ),
            const SizedBox(height: 12),
            Text(value,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 26,
                  fontWeight: FontWeight.w700,
                  color: valueColor ?? theme.colorScheme.onSurface,
                )),
          ],
        ),
      ),
    );
  }
}
