import 'package:flutter_test/flutter_test.dart';
import 'package:gubernator_web/utils/log_buffer.dart';

void main() {
  group('LogBuffer', () {
    test('keeps only the newest maxLines', () {
      final b = LogBuffer(maxLines: 3);
      for (var i = 0; i < 5; i++) {
        b.add(LogLine('stdout', 'l$i'));
      }
      expect(b.lines.map((l) => l.text), ['l2', 'l3', 'l4']);
    });

    test('pause holds lines back until resume', () {
      final b = LogBuffer(maxLines: 10);
      b.add(const LogLine('stdout', 'a'));
      b.pause();
      b.add(const LogLine('stdout', 'b'));
      b.add(const LogLine('stderr', 'c'));
      expect(b.lines.map((l) => l.text), ['a']);
      expect(b.pendingCount, 2);
      b.resume();
      expect(b.lines.map((l) => l.text), ['a', 'b', 'c']);
      expect(b.pendingCount, 0);
    });

    test('pending lines are bounded too', () {
      final b = LogBuffer(maxLines: 2)..pause();
      for (var i = 0; i < 5; i++) {
        b.add(LogLine('stdout', 'p$i'));
      }
      b.resume();
      expect(b.lines.map((l) => l.text), ['p3', 'p4']);
    });

    test('filter is case-insensitive and clear empties everything', () {
      final b = LogBuffer();
      b.add(const LogLine('stdout', 'Error: boom'));
      b.add(const LogLine('stdout', 'all good'));
      expect(b.filtered('ERROR').length, 1);
      expect(b.filtered('  ').length, 2);
      b.clear();
      expect(b.lines, isEmpty);
    });
  });

  group('LogFrame.parse', () {
    test('parses a line frame', () {
      final f = LogFrame.parse('{"stream":"stderr","line":"oops"}')!;
      expect(f.line!.stream, 'stderr');
      expect(f.line!.text, 'oops');
      expect(f.event, isNull);
    });

    test('parses event frames', () {
      expect(LogFrame.parse('{"event":"eof"}')!.event, 'eof');
      final e = LogFrame.parse('{"event":"error","message":"x"}')!;
      expect(e.event, 'error');
      expect(e.message, 'x');
    });

    test('rejects garbage', () {
      expect(LogFrame.parse('not json'), isNull);
      expect(LogFrame.parse('[1,2]'), isNull);
    });
  });

  group('generation', () {
    test('changes only when visible lines change', () {
      final b = LogBuffer(maxLines: 5);
      final g0 = b.generation;
      b.add(const LogLine('stdout', 'a'));
      final g1 = b.generation;
      expect(g1, isNot(g0));
      b.pause();
      b.add(const LogLine('stdout', 'held'));
      expect(b.generation, g1);
      b.resume();
      final g2 = b.generation;
      expect(g2, isNot(g1));
      b.clear();
      expect(b.generation, isNot(g2));
    });
  });

  group('taskLogsStreamUri', () {
    test('uses wss on https and the page port', () {
      final u = taskLogsStreamUri(Uri.parse('https://gbnt.example:4001/'), 't1');
      expect(u.toString(), 'wss://gbnt.example:4001/api/task/t1/logs/stream?tail=200');
    });

    test('redirects dev server ports to the backend', () {
      final u = taskLogsStreamUri(Uri.parse('http://localhost:54321/'), 't1', tail: 50);
      expect(u.toString(), 'ws://localhost:4001/api/task/t1/logs/stream?tail=50');
    });
  });
}
