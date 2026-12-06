import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:gubernator_web/widgets/log_viewer_dialog.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

class _FakeSink extends Fake implements WebSocketSink {
  bool closed = false;

  @override
  Future<void> close([int? closeCode, String? closeReason]) async => closed = true;
}

class _FakeChannel extends Fake implements WebSocketChannel {
  final StreamController<dynamic> controller = StreamController<dynamic>();
  final Completer<void> readyCompleter = Completer<void>();
  final _FakeSink fakeSink = _FakeSink();

  @override
  Stream<dynamic> get stream => controller.stream;

  @override
  WebSocketSink get sink => fakeSink;

  @override
  Future<void> get ready => readyCompleter.future;
}

Future<void> _open(WidgetTester tester, _FakeChannel channel, {Future<String> Function(String)? snapshot}) async {
  await tester.pumpWidget(MaterialApp(
    home: Scaffold(
      body: LogViewerDialog(
        taskId: 't1',
        containerName: 'web-1',
        connect: (_) => channel,
        loadSnapshot: snapshot ?? (_) async => '',
        copyText: (_) async => true,
      ),
    ),
  ));
}

void main() {
  testWidgets('renders streamed lines without any other trigger', (tester) async {
    final channel = _FakeChannel();
    await _open(tester, channel);
    expect(find.text('Connecting'), findsOneWidget);

    channel.readyCompleter.complete();
    await tester.pump();
    expect(find.text('Live'), findsOneWidget);
    expect(find.text('No log lines yet.'), findsOneWidget);

    channel.controller.add('{"stream":"stdout","line":"hello world"}');
    await tester.idle();
    // A frame must be requested by the message itself, not by some other event.
    expect(tester.binding.hasScheduledFrame, isTrue);
    await tester.pump();
    expect(find.text('hello world'), findsOneWidget);

    channel.controller.add('{"stream":"stderr","line":"second line"}');
    await tester.idle();
    await tester.pump();
    expect(find.text('second line'), findsOneWidget);
  });

  testWidgets('shows the end of the stream', (tester) async {
    final channel = _FakeChannel();
    await _open(tester, channel);
    channel.controller.add('{"stream":"stdout","line":"a"}');
    channel.controller.add('{"event":"eof"}');
    await tester.idle();
    await tester.pump();
    expect(find.text('Container stopped logging'), findsOneWidget);
    expect(find.text('Reconnect'), findsOneWidget);
  });

  testWidgets('shows the server stream cap as an informational status', (tester) async {
    final channel = _FakeChannel();
    await _open(tester, channel);
    channel.controller.add('{"stream":"stdout","line":"a"}');
    channel.controller.add('{"event":"timeout","message":"maximum stream duration reached"}');
    await tester.idle();
    await tester.pump();
    expect(find.text('Stream ended after 1h'), findsOneWidget);
    expect(find.text('maximum stream duration reached'), findsNothing);
    expect(find.text('Reconnect'), findsOneWidget);
  });

  testWidgets('falls back to the REST snapshot when the stream fails', (tester) async {
    final channel = _FakeChannel();
    await _open(tester, channel, snapshot: (_) async => 'old one\nold two\n');
    channel.controller.addError('403');
    await tester.idle();
    await tester.pump();
    expect(find.text('old one'), findsOneWidget);
    expect(find.text('old two'), findsOneWidget);
    expect(find.textContaining('Live stream unavailable'), findsOneWidget);
    expect(find.text('Reconnect'), findsOneWidget);
  });

  testWidgets('does not fall back once lines were streamed', (tester) async {
    final channel = _FakeChannel();
    var snapshotCalls = 0;
    await _open(tester, channel, snapshot: (_) async {
      snapshotCalls++;
      return 'old';
    });
    channel.controller.add('{"stream":"stdout","line":"live"}');
    await tester.idle();
    await tester.pump();
    await channel.controller.close();
    await tester.idle();
    await tester.pump();
    expect(snapshotCalls, 0);
    expect(find.text('live'), findsOneWidget);
    expect(find.text('Connection closed'), findsOneWidget);
  });

  testWidgets('allows reconnect when the handshake hangs', (tester) async {
    final channel = _FakeChannel();
    await _open(tester, channel);
    expect(find.text('Reconnect'), findsNothing);
    await tester.pump(const Duration(seconds: 9));
    expect(find.text('Reconnect'), findsOneWidget);
  });

  testWidgets('filters streamed lines and keeps the counter in step', (tester) async {
    final channel = _FakeChannel();
    await _open(tester, channel);
    channel.readyCompleter.complete();
    await tester.pump();

    await tester.enterText(find.widgetWithText(TextField, 'Filter lines'), 'err');
    await tester.pump();

    channel.controller.add('{"stream":"stdout","line":"all good"}');
    channel.controller.add('{"stream":"stderr","line":"an error here"}');
    await tester.idle();
    await tester.pump();
    expect(find.text('an error here'), findsOneWidget);
    expect(find.text('all good'), findsNothing);
    expect(find.textContaining('1/2 lines'), findsOneWidget);

    channel.controller.add('{"stream":"stderr","line":"another err"}');
    await tester.idle();
    await tester.pump();
    expect(find.text('another err'), findsOneWidget);
    expect(find.textContaining('2/3 lines'), findsOneWidget);
  });
}
