import 'dart:convert';
import 'dart:typed_data';

import 'package:crypto/crypto.dart';

import 'cipher.dart';

/// The phone's side of Noise_NNpsk0_25519_ChaChaPoly_SHA256.
/// Both sides prove they hold the setup key, and every session gets new keys.
class NoiseHandshake {
  NoiseHandshake._(this._psk, this._private, this._public, this._h, this._ck);

  static final _cipher = Cipher.instance;

  final List<int> _psk, _private, _public;
  List<int> _h;
  List<int> _ck;
  List<int> _k = const [];

  static Future<NoiseHandshake> start(List<int> psk, String prologue) async {
    final h = _hash(ascii.encode('Noise_NNpsk0_25519_ChaChaPoly_SHA256'));
    final pair = await _cipher.newPair();
    return NoiseHandshake._(psk, pair.private, pair.public, _hash([...h, ...utf8.encode(prologue)]), h);
  }

  Future<Uint8List> writeHello() async {
    final k = _hkdf(_ck, _psk, 3);
    _ck = k[0];
    _h = _hash([..._h, ...k[1]]);
    _k = k[2];
    _mixPublic(_public);
    final tag = await _cipher.seal(_k, noiseNonce(0), _h, const []);
    _h = _hash([..._h, ...tag]);
    return Uint8List.fromList([..._public, ...tag]);
  }

  Future<NoiseSession> readReply(List<int> m) async {
    if (m.length != 48) throw const FormatException('bad handshake reply');
    final pub = m.sublist(0, 32), tag = m.sublist(32);
    _mixPublic(pub);
    _mixKey(await _cipher.shared(_private, pub));
    await _cipher.open(_k, noiseNonce(0), _h, tag);
    final k = _hkdf(_ck, const [], 2);
    return NoiseSession._(k[0], k[1]);
  }

  void _mixPublic(List<int> pub) {
    _h = _hash([..._h, ...pub]);
    _mixKey(pub);
  }

  void _mixKey(List<int> input) {
    final k = _hkdf(_ck, input, 2);
    _ck = k[0];
    _k = k[1];
  }

  static List<int> _hash(List<int> b) => sha256.convert(b).bytes;

  static List<List<int>> _hkdf(List<int> ck, List<int> input, int n) {
    final mac = Hmac(sha256, Hmac(sha256, ck).convert(input).bytes);
    final out = <List<int>>[];
    for (var i = 1; i <= n; i++) {
      out.add(mac.convert([if (out.isNotEmpty) ...out.last, i]).bytes);
    }
    return out;
  }
}

Uint8List noiseNonce(int n) => Uint8List(12)..buffer.asByteData().setUint32(4, n, Endian.little);

class NoiseSession {
  NoiseSession._(this._send, this._receive);
  final List<int> _send, _receive;
  int _sent = 0, _received = 0;

  Future<Uint8List> encrypt(List<int> m) => Cipher.instance.seal(_send, noiseNonce(_sent++), const [], m);

  Future<List<int>> decrypt(List<int> m) {
    if (m.length < 16) throw const FormatException('message too short');
    return Cipher.instance.open(_receive, noiseNonce(_received++), const [], m);
  }
}
