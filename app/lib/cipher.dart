import 'package:cryptography/cryptography.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

/// X25519 and ChaCha20-Poly1305. On iPhone and iPad these come from Apple's CryptoKit
/// (ios/Runner/AppDelegate.swift): the app's export statement, ITSAppUsesNonExemptEncryption = NO,
/// is only true as long as no other encryption is used there.
abstract class Cipher {
  static final Cipher instance = defaultTargetPlatform == TargetPlatform.iOS ? AppleCipher() : DartCipher();

  Future<({List<int> private, List<int> public})> newPair();
  Future<List<int>> shared(List<int> private, List<int> remotePublic);

  /// Returns the encrypted text followed by its 16-byte tag.
  Future<Uint8List> seal(List<int> key, List<int> nonce, List<int> aad, List<int> text);
  Future<Uint8List> open(List<int> key, List<int> nonce, List<int> aad, List<int> sealed);
}

class AppleCipher implements Cipher {
  static const _channel = MethodChannel('gateway_setup/cryptokit');

  Future<Uint8List> _call(String method, List<List<int>> args) async =>
      (await _channel.invokeMethod<Uint8List>(method, [for (final a in args) Uint8List.fromList(a)]))!;

  @override
  Future<({List<int> private, List<int> public})> newPair() async {
    final both = await _call('newPair', const []);
    return (private: both.sublist(0, 32), public: both.sublist(32));
  }

  @override
  Future<List<int>> shared(List<int> private, List<int> remotePublic) => _call('shared', [private, remotePublic]);

  @override
  Future<Uint8List> seal(List<int> key, List<int> nonce, List<int> aad, List<int> text) =>
      _call('seal', [key, nonce, aad, text]);

  @override
  Future<Uint8List> open(List<int> key, List<int> nonce, List<int> aad, List<int> sealed) =>
      _call('open', [key, nonce, aad, sealed]);
}

class DartCipher implements Cipher {
  final _x25519 = X25519();
  final _aead = Chacha20.poly1305Aead();

  @override
  Future<({List<int> private, List<int> public})> newPair() async {
    final pair = await _x25519.newKeyPair();
    return (private: await pair.extractPrivateKeyBytes(), public: (await pair.extractPublicKey()).bytes);
  }

  @override
  Future<List<int>> shared(List<int> private, List<int> remotePublic) async => (await _x25519.sharedSecretKey(
        keyPair: await _x25519.newKeyPairFromSeed(private),
        remotePublicKey: SimplePublicKey(remotePublic, type: KeyPairType.x25519),
      ))
          .extractBytes();

  @override
  Future<Uint8List> seal(List<int> key, List<int> nonce, List<int> aad, List<int> text) async {
    final b = await _aead.encrypt(text, secretKey: SecretKey(key), nonce: nonce, aad: aad);
    return Uint8List.fromList([...b.cipherText, ...b.mac.bytes]);
  }

  @override
  Future<Uint8List> open(List<int> key, List<int> nonce, List<int> aad, List<int> sealed) async {
    final cut = sealed.length - 16;
    return Uint8List.fromList(await _aead.decrypt(
        SecretBox(sealed.sublist(0, cut), nonce: nonce, mac: Mac(sealed.sublist(cut))),
        secretKey: SecretKey(key),
        aad: aad));
  }
}
