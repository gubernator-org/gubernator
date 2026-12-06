import 'dart:collection';
import 'dart:convert';

/// One rendered line of a live container log.
class LogLine {
  final String stream; // stdout, stderr or system
  final String text;

  const LogLine(this.stream, this.text);
}

/// A decoded frame from the `/api/task/:id/logs/stream` WebSocket.
class LogFrame {
  final LogLine? line;
  final String? event; // eof, timeout or error
  final String? message;

  const LogFrame({this.line, this.event, this.message});

  /// Parses a JSON text frame; returns null when it is not a valid frame.
  static LogFrame? parse(String raw) {
    try {
      final data = jsonDecode(raw);
      if (data is! Map) return null;
      final event = data['event'] as String?;
      if (event != null && event.isNotEmpty) {
        return LogFrame(event: event, message: data['message'] as String?);
      }
      return LogFrame(
        line: LogLine((data['stream'] as String?) ?? 'stdout', (data['line'] as String?) ?? ''),
      );
    } catch (_) {
      return null;
    }
  }
}

/// Bounded line buffer with pause and text filtering.
///
/// While paused, new lines are held back (and also bounded) so the view stays
/// still; they are appended when the buffer is resumed.
class LogBuffer {
  final int maxLines;
  final List<LogLine> _lines = [];
  final List<LogLine> _pending = [];
  bool _paused = false;
  int _generation = 0;

  LogBuffer({this.maxLines = 5000});

  bool get paused => _paused;
  int get pendingCount => _pending.length;
  int get length => _lines.length;
  // Changes whenever the visible lines change, so callers can cache derived views.
  int get generation => _generation;
  // A view, not a copy: the buffer can hold thousands of lines and is read every frame.
  List<LogLine> get lines => UnmodifiableListView(_lines);

  void add(LogLine line) {
    if (_paused) {
      _pending.add(line);
      _trim(_pending);
    } else {
      _lines.add(line);
      _trim(_lines);
      _generation++;
    }
  }

  void _trim(List<LogLine> list) {
    final extra = list.length - maxLines;
    if (extra > 0) list.removeRange(0, extra);
  }

  void pause() => _paused = true;

  void resume() {
    _paused = false;
    _lines.addAll(_pending);
    _pending.clear();
    _trim(_lines);
    _generation++;
  }

  void clear() {
    _lines.clear();
    _pending.clear();
    _generation++;
  }

  /// Lines containing [query] (case-insensitive); all lines when it is empty.
  List<LogLine> filtered(String query) {
    final q = query.trim().toLowerCase();
    if (q.isEmpty) return lines;
    return _lines.where((l) => l.text.toLowerCase().contains(q)).toList();
  }
}

/// Builds the WebSocket URI for a task's live log stream, following the same
/// host/port rules as the shell dialog (cookie-authenticated, same origin).
Uri taskLogsStreamUri(Uri base, String taskId, {int tail = 200}) {
  final wsHost = base.host;
  var wsPort = base.port;
  // Flutter dev server ports (50000+) do not serve the API: talk to the backend directly.
  if (wsPort > 10000) wsPort = 4001;
  return Uri(
    scheme: base.scheme == 'https' ? 'wss' : 'ws',
    host: wsHost.isEmpty ? 'localhost' : wsHost,
    port: wsPort,
    path: '/api/task/$taskId/logs/stream',
    queryParameters: {'tail': '$tail'},
  );
}
