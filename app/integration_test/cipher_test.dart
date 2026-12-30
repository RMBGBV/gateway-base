import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:gateway_setup/cipher.dart';
import 'package:integration_test/integration_test.dart';

/// On an iPhone, iPad or simulator: CryptoKit and the Dart library must agree in both directions.
void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('CryptoKit matches', (t) async {
    expect(Cipher.instance, isA<AppleCipher>());
    final apple = AppleCipher(), dart = DartCipher();
    final a = await apple.newPair(), d = await dart.newPair();
    final key = await apple.shared(a.private, d.public);
    expect(key, await dart.shared(d.private, a.public));
    final nonce = List.generate(12, (i) => i);
    for (final n in [0, 1, 15, 16, 200, 5000]) {
      final text = Uint8List.fromList(List.generate(n, (i) => i % 251));
      final aad = List.filled(n % 40, 7);
      final box = await apple.seal(key, nonce, aad, text);
      expect(box, await dart.seal(key, nonce, aad, text));
      expect(await dart.open(key, nonce, aad, box), text);
      expect(await apple.open(key, nonce, aad, box), text);
      final bad = Uint8List.fromList(box)..[n ~/ 2] ^= 1;
      await expectLater(apple.open(key, nonce, aad, bad), throwsA(anything));
    }
  });
}
