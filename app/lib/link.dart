import 'dart:async';
import 'dart:io';
import 'dart:typed_data';

import 'package:universal_ble/universal_ble.dart';

/// Moves small packets to and from a gateway.
abstract class PacketLink {
  int get packetSize;
  Stream<Uint8List> get packets;
  Future<void> get closed;
  Future<void> send(Uint8List packet);
  Future<void> close();
}

const gatewayService = '7a1e0001-5c5b-4b0e-9f3a-2f6d8c1b0a10';
const _writeChar = '7a1e0002-5c5b-4b0e-9f3a-2f6d8c1b0a10';
const _notifyChar = '7a1e0003-5c5b-4b0e-9f3a-2f6d8c1b0a10';

class BleLink implements PacketLink {
  BleLink._(this._id);
  final String _id;
  final _closed = Completer<void>();
  final _packets = StreamController<Uint8List>.broadcast();
  final _subs = <StreamSubscription<Object?>>[];
  @override
  int packetSize = 20;

  static Future<BleLink> connect(String id) async {
    final l = BleLink._(id);
    try {
      await UniversalBle.connect(id, timeout: const Duration(seconds: 15));
      l._subs.add(UniversalBle.connectionStream(id).listen((up) {
        if (!up) l._end();
      }));
      await UniversalBle.discoverServices(id);
      try {
        l.packetSize = (await UniversalBle.requestMtu(id, 247) - 3).clamp(20, 244);
      } catch (_) {/* the smallest size always works */}
      l._subs.add(UniversalBle.characteristicValueStream(id, _notifyChar).listen(l._packets.add));
      await UniversalBle.subscribeNotifications(id, gatewayService, _notifyChar);
      return l;
    } catch (_) {
      await l.close();
      rethrow;
    }
  }

  void _end() {
    if (_closed.isCompleted) return;
    _closed.complete();
    for (final s in _subs) {
      s.cancel();
    }
    _packets.close();
  }

  @override
  Stream<Uint8List> get packets => _packets.stream;
  @override
  Future<void> get closed => _closed.future;
  @override
  Future<void> send(Uint8List p) => UniversalBle.write(_id, gatewayService, _writeChar, p);
  @override
  Future<void> close() async {
    _end();
    try {
      await UniversalBle.disconnect(_id);
    } catch (_) {/* already gone */}
  }
}

/// Talks to `gatewayd -demo` on this computer; for development only.
class DemoLink implements PacketLink {
  DemoLink._(this._s) {
    var buf = <int>[];
    _s.listen((b) {
      buf.addAll(b);
      while (buf.length >= 2 && buf.length >= 2 + (buf[0] << 8 | buf[1])) {
        final n = 2 + (buf[0] << 8 | buf[1]);
        _packets.add(Uint8List.fromList(buf.sublist(2, n)));
        buf = buf.sublist(n);
      }
    }, onDone: _end, onError: (_) => _end());
  }
  static Future<DemoLink> connect() async => DemoLink._(await Socket.connect('127.0.0.1', 8089));

  final Socket _s;
  final _packets = StreamController<Uint8List>.broadcast();
  final _closed = Completer<void>();
  void _end() {
    if (!_closed.isCompleted) _closed.complete();
  }

  @override
  int get packetSize => 100;
  @override
  Stream<Uint8List> get packets => _packets.stream;
  @override
  Future<void> get closed => _closed.future;
  @override
  Future<void> send(Uint8List p) async => _s.add([p.length >> 8, p.length & 255, ...p]);
  @override
  Future<void> close() async {
    _s.destroy();
    _end();
  }
}
