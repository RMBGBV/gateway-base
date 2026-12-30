import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'dart:typed_data';

import 'link.dart';
import 'noise.dart';

class GatewayException implements Exception {
  const GatewayException(this.message);
  final String message;
  @override
  String toString() => message;
}

/// Sends API requests to one gateway over an encrypted link.
class GatewayClient {
  GatewayClient._(this._link);
  static const _handshake = 1, _data = 2, _refused = 3;

  final PacketLink _link;
  late final NoiseSession _session;
  final _waiting = <int, Completer<Map<String, dynamic>>>{};
  final _messages = StreamController<Uint8List>();
  final _part = BytesBuilder();
  Future<void> _sending = Future.value();
  int _id = 0;
  bool _lost = false;

  Future<void> get closed => _link.closed;

  static Future<GatewayClient> open(PacketLink link, List<List<int>> keys) async {
    final c = GatewayClient._(link);
    link.packets.listen((p) {
      if (p.isEmpty) return;
      c._part.add(Uint8List.sublistView(p, 1));
      if (p[0] == 1) c._messages.add(c._part.takeBytes());
    });
    unawaited(link.closed.then((_) => c._fail()));
    try {
      final incoming = StreamIterator(c._messages.stream);
      for (final key in keys) {
        final hs = await NoiseHandshake.start(key, 'gateway-setup/1');
        await c._send(_handshake, await hs.writeHello()).catchError((Object e) {
          // the gateway also reports a refused key as a failed write; its answer says why
          if (c._lost) throw e;
        });
        if (!await incoming.moveNext().timeout(const Duration(seconds: 10))) throw const GatewayException('The gateway hung up.');
        final m = incoming.current;
        if (m[0] == _refused) {
          if (utf8.decode(m.sublist(1)) != 'closed') continue; // try the next key
          throw const GatewayException('Setup is closed. Unplug the gateway, plug it back in and try again within 5 minutes.');
        }
        if (m[0] != _handshake) throw const GatewayException('Unexpected answer from the gateway.');
        c._session = await hs.readReply(m.sublist(1));
        unawaited(c._read(incoming));
        return c;
      }
      throw const GatewayException('This app does not have the right key for this gateway.');
    } catch (_) {
      await link.close();
      rethrow;
    }
  }

  Future<void> _read(StreamIterator<Uint8List> incoming) async {
    try {
      while (await incoming.moveNext()) {
        final m = incoming.current;
        if (m[0] != _data) continue;
        final r = jsonDecode(utf8.decode(await _session.decrypt(m.sublist(1)))) as Map<String, dynamic>;
        _waiting.remove(r['id'])?.complete(r);
      }
    } catch (_) {
      await close(); // out of step or altered: never continue on a damaged session
    }
  }

  void _fail() {
    _lost = true;
    final w = [..._waiting.values];
    _waiting.clear();
    for (final c in w) {
      c.completeError(const GatewayException('The connection to the gateway was lost.'));
    }
    _messages.close();
  }

  Future<void> _send(int kind, List<int> body) async {
    final m = Uint8List.fromList([kind, ...body]);
    final size = _link.packetSize - 1;
    for (var at = 0; at < m.length; at += size) {
      final end = min(at + size, m.length);
      await _link.send(Uint8List.fromList([end == m.length ? 1 : 0, ...m.sublist(at, end)]));
    }
  }

  Future<dynamic> request(String method, String path, [Object? body]) async {
    if (_lost) throw const GatewayException('The connection to the gateway was lost.');
    final id = ++_id, done = Completer<Map<String, dynamic>>();
    _waiting[id] = done;
    final json = utf8.encode(jsonEncode({'id': id, 'method': method, 'path': path, 'body': ?body}));
    // one message at a time, so packets of two messages never mix
    final sent = _sending = _sending.catchError((_) {}).then((_) async => _send(_data, await _session.encrypt(json)));
    try {
      await sent;
      final r = await done.future.timeout(const Duration(seconds: int.fromEnvironment("ASK_TIMEOUT", defaultValue: 80)));
      final b = r['body'];
      if (r['status'] != 200) throw GatewayException(b is Map && b['error'] is String ? b['error'] as String : 'Something went wrong.');
      return b;
    } on TimeoutException {
      throw const GatewayException('The gateway did not answer.');
    } finally {
      _waiting.remove(id);
    }
  }

  Future<void> close() => _link.close();
}
