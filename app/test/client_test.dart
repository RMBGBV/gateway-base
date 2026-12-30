@Tags(['demo'])
library;

import 'package:flutter_test/flutter_test.dart';
import 'package:gateway_setup/client.dart';
import 'package:gateway_setup/link.dart';

/// Needs `go run . -demo` in ../gatewayd: checks our encryption against the daemon's.
void main() {
  final keys = [List.filled(32, 9), List.filled(32, 0)]; // the second one fits

  test('talks to the daemon', () async {
    final c = await GatewayClient.open(await DemoLink.connect(), keys);
    final s = await c.request('GET', '/v1/status');
    expect(s['serial'], 'DEMO');
    final many = await Future.wait([for (var i = 0; i < 3; i++) c.request('GET', '/v1/info')]);
    expect(many.every((m) => m['serial'] == 'DEMO'), isTrue);
    expect((await c.request('PATCH', '/v1/config', {'name': 'Hall'}))['name'], 'Hall');
    await expectLater(c.request('PATCH', '/v1/config', {'nope': 1}), throwsA(isA<GatewayException>()));
    expect(await c.request('GET', '/v1/ble/devices'), hasLength(2));
    await c.close();
    await expectLater(c.request('GET', '/v1/status'), throwsA(anything));
  });

  test('a wrong key is refused', () async {
    await expectLater(GatewayClient.open(await DemoLink.connect(), [List.filled(32, 1)]),
        throwsA(isA<GatewayException>().having((e) => e.message, 'message', contains('right key'))));
  });
}
