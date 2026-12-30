// Real Bluetooth against a real gateway with setup open.
// ignore_for_file: avoid_print
import 'package:flutter_test/flutter_test.dart';
import 'package:gateway_setup/client.dart';
import 'package:gateway_setup/key.dart';
import 'package:gateway_setup/link.dart';
import 'package:integration_test/integration_test.dart';
import 'package:universal_ble/universal_ble.dart';

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  Future<BleDevice> find() async {
    final hit = UniversalBle.scanStream.first.timeout(const Duration(seconds: 20));
    await UniversalBle.startScan(scanFilter: ScanFilter(withServices: [gatewayService]));
    final d = await hit;
    await UniversalBle.stopScan();
    return d;
  }

  test('sets up over the air', () async {
    var st = AvailabilityState.unknown;
    for (var i = 0; i < 45 && st != AvailabilityState.poweredOn; i++) {
      st = await UniversalBle.getBluetoothAvailabilityState();
      if (st != AvailabilityState.poweredOn) await Future<void>.delayed(const Duration(seconds: 1));
    }
    print('RESULT bluetooth: $st');
    expect(st, AvailabilityState.poweredOn);
    for (var round = 1; round <= 5; round++) {
      final t = Stopwatch()..start();
      final d = await find();
      final found = t.elapsedMilliseconds;
      final link = await BleLink.connect(d.deviceId);
      final c = await GatewayClient.open(link, [List.filled(32, 2), ...setupKeys()]);
      final ready = t.elapsedMilliseconds;
      final s = await c.request('GET', '/v1/status');
      print('RESULT round $round: ${d.name} ${d.rssi} dBm, found ${found}ms, secure ${ready}ms, status ${t.elapsedMilliseconds}ms, packets ${link.packetSize}, online ${s['uplink']['online']}');
      if (round == 1) {
        final u = Stopwatch()..start();
        for (var i = 0; i < 20; i++) {
          await c.request('GET', '/v1/status');
        }
        print('RESULT 20 status requests: ${u.elapsedMilliseconds}ms');
        final list = await c.request('GET', '/v1/ble/devices') as List;
        print('RESULT gateway scanned for devices while linked: ${list.length} devices');
        await c.request('POST', '/v1/identify');
      }
      await c.close();
      await Future<void>.delayed(const Duration(milliseconds: 1500));
    }
    final link = await BleLink.connect((await find()).deviceId);
    await expectLater(GatewayClient.open(link, [List.filled(32, 1)]), throwsA(isA<GatewayException>()));
    print('RESULT wrong key refused');
  }, timeout: const Timeout(Duration(seconds: 170)));

  // Changes nothing for good: the connection change is cancelled. Setup is closed afterwards.
  test('configures and finishes over the air', () async {
    final c = await GatewayClient.open(await BleLink.connect((await find()).deviceId), [List.filled(32, 2), ...setupKeys()]);
    Future<Map<String, dynamic>> status() async => await c.request('GET', '/v1/status') as Map<String, dynamic>;
    final before = await status();
    final old = before['config']['name'] as String, mode = before['config']['uplink'] as String;
    print('RESULT setup window: ${before['setup']}');
    expect((await c.request('PATCH', '/v1/config', {'name': 'RADIO-TEST'}))['name'], 'RADIO-TEST');
    await c.request('PATCH', '/v1/config', {'name': old});
    print('RESULT Wi-Fi networks: ${(await c.request('GET', '/v1/wifi/networks') as List).length}');
    Future<String> active(String want) async {
      final t = Stopwatch()..start();
      while (t.elapsed.inSeconds < 40) {
        final u = (await status())['uplink'];
        if (u['active'] == want && u['online'] == true) return '$want online after ${t.elapsedMilliseconds}ms';
        await Future<void>.delayed(const Duration(milliseconds: 500));
      }
      throw StateError('$want did not come online');
    }

    if (mode == 'wifi') {
      await c.request('PUT', '/v1/uplink', {'mode': 'lte'});
      print('RESULT ${await active('ppp0')}, still connected over Bluetooth');
      await c.request('POST', '/v1/uplink/cancel');
      print('RESULT cancelled: ${await active('wlan0')}');
    }
    await c.request('POST', '/v1/setup/finish');
    await c.closed.timeout(const Duration(seconds: 10));
    await Future<void>.delayed(const Duration(seconds: 3));
    await expectLater(find(), throwsA(anything));
    await UniversalBle.stopScan();
    print('RESULT finished: no longer visible');
  }, timeout: const Timeout(Duration(seconds: 150)));
}
