import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:gubernator_web/models/cluster_models.dart';
import 'package:gubernator_web/utils/runtime_capabilities.dart';
import 'package:gubernator_web/widgets/common_widgets.dart';

void main() {
  group('RuntimeCapabilities', () {
    test('Docker runtime enables shell, pause, and GPU autoscale', () {
      final caps = RuntimeCapabilities.forRuntime('docker');
      expect(caps.isDocker, isTrue);
      expect(caps.isUnikernel, isFalse);
      expect(caps.isHybrid, isFalse);
      expect(caps.supportsShell, isTrue);
      expect(caps.supportsPause, isTrue);
      expect(caps.supportsGpuAutoscale, isTrue);
      expect(caps.supportsCpuAutoscale, isTrue);
      expect(caps.logsActionLabel, 'Logs');
    });

    test('Unikernel runtime disables shell, pause, and GPU autoscale', () {
      final caps = RuntimeCapabilities.forRuntime('unikernel');
      expect(caps.isUnikernel, isTrue);
      expect(caps.isDocker, isFalse);
      expect(caps.supportsShell, isFalse);
      expect(caps.supportsPause, isFalse);
      expect(caps.supportsGpuAutoscale, isFalse);
      expect(caps.supportsCpuAutoscale, isTrue);
      expect(caps.logsActionLabel, 'Serial Logs');
      expect(caps.unsupportedReason('shell'), contains('Unikernel'));
    });

    test('Normalizes runtime aliases and hybrid stacks', () {
      expect(RuntimeCapabilities.normalize('kraft'), 'unikernel');
      expect(RuntimeCapabilities.normalize('qemu'), 'unikernel');
      expect(RuntimeCapabilities.normalize('hybrid'), 'hybrid');
      expect(RuntimeCapabilities.normalize(null), 'docker');
    });
  });

  group('Cluster models runtime JSON parsing', () {
    test('StackModel parses docker, unikernel, and hybrid runtimes', () {
      final dockerStack = StackModel.fromJson({'id': 's1', 'name': 'web'});
      expect(dockerStack.runtime, 'docker');
      expect(dockerStack.isDocker, isTrue);

      final ukStack = StackModel.fromJson({'id': 's2', 'name': 'uk', 'runtime': 'unikernel'});
      expect(ukStack.isUnikernel, isTrue);

      final hybridStack = StackModel.fromJson({'id': 's3', 'name': 'mix', 'runtime': 'hybrid'});
      expect(hybridStack.isHybrid, isTrue);
    });

    test('Task and Node expose runtime capabilities', () {
      final task = Task.fromJson({
        'id': 't1',
        'service_id': 'svc1',
        'node_id': 'n1',
        'status': 'running',
        'runtime': 'unikernel',
      });
      expect(task.isUnikernel, isTrue);

      final node = Node.fromJson({
        'id': 'n1',
        'ip': '10.0.0.1',
        'role': 'worker',
        'status': 'active',
        'labels': {
          'gbnt.node.runtime.docker': 'true',
          'gbnt.node.runtime.unikernel': 'true',
          'gbnt.node.unikernel.driver': 'kraft',
          'gbnt.node.unikernel.kvm': 'true',
        },
      });
      expect(node.supportsDocker, isTrue);
      expect(node.supportsUnikernel, isTrue);
      expect(node.unikernelDriver, 'kraft');
      expect(node.hasKvm, isTrue);
    });
  });

  group('RuntimeBadge widget rendering', () {
    testWidgets('Renders DOCKER, UNIKERNEL, and dual-icon HYBRID badges', (tester) async {
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(
            body: Column(
              children: [
                RuntimeBadge(runtime: 'docker', showLabel: true),
                RuntimeBadge(runtime: 'unikernel', showLabel: true),
                RuntimeBadge(runtime: 'hybrid', showLabel: true),
              ],
            ),
          ),
        ),
      );

      expect(find.text('DOCKER'), findsOneWidget);
      expect(find.text('UNIKERNEL'), findsOneWidget);
      expect(find.text('HYBRID'), findsOneWidget);
      // Hybrid renders both Docker + Unikernel icons, plus 1 Docker + 1 Unikernel = 4 RuntimeIcon widgets total
      expect(find.byType(RuntimeIcon), findsNWidgets(4));
    });
  });
}
