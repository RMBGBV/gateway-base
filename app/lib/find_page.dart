import 'dart:async';

import 'package:flutter/material.dart';
import 'package:universal_ble/universal_ble.dart';

import 'client.dart';
import 'key.dart';
import 'link.dart';
import 'main.dart';
import 'setup_page.dart';

/// Built with --dart-define=DEMO=true the app talks to `gatewayd -demo` instead of Bluetooth.
const demo = bool.fromEnvironment('DEMO');

class _Found {
  _Found(this.id, this.name, this.rssi) : seen = DateTime.now();
  final String id, name;
  final int rssi;
  final DateTime seen;
}

class FindPage extends StatefulWidget {
  const FindPage({super.key});
  @override
  State<FindPage> createState() => _FindPageState();
}

class _FindPageState extends State<FindPage> {
  final _found = <String, _Found>{};
  final _subs = <StreamSubscription<Object?>>[];
  Timer? _tidy;
  String? _problem, _connecting;
  bool _scanning = false;

  @override
  void initState() {
    super.initState();
    if (demo) {
      _found['demo'] = _Found('demo', 'Gateway DEMO', -48);
      return;
    }
    _subs.add(UniversalBle.scanStream.listen((d) {
      final name = d.name?.trim() ?? '';
      setState(() => _found[d.deviceId] = _Found(d.deviceId, name.isEmpty ? 'Gateway' : name, d.rssi ?? -100));
    }));
    _subs.add(UniversalBle.availabilityStream.listen((_) => _scan()));
    _tidy = Timer.periodic(const Duration(seconds: 2), (_) {
      if (_connecting != null) return;
      final old = DateTime.now().subtract(const Duration(seconds: 12));
      setState(() => _found.removeWhere((_, f) => f.seen.isBefore(old)));
    });
    _scan();
  }

  @override
  void dispose() {
    _tidy?.cancel();
    for (final s in _subs) {
      s.cancel();
    }
    super.dispose();
  }

  Future<void> _scan() async {
    if (demo || _scanning || _connecting != null) return;
    _scanning = true;
    try {
      await UniversalBle.requestPermissions();
      final state = await UniversalBle.getBluetoothAvailabilityState();
      if (state == AvailabilityState.poweredOn) {
        await UniversalBle.startScan(scanFilter: ScanFilter(withServices: [gatewayService]));
        _problem = null;
      } else {
        _scanning = false;
        _problem = switch (state) {
          AvailabilityState.poweredOff => 'Bluetooth is off. Turn it on to find gateways.',
          AvailabilityState.unauthorized => 'This app may not use Bluetooth. Allow it in the device settings.',
          AvailabilityState.unsupported => 'This device has no Bluetooth.',
          _ => null, // still starting
        };
      }
    } catch (e) {
      _scanning = false;
      _problem = 'Bluetooth is not available: $e';
    }
    if (mounted) setState(() {});
  }

  Future<void> _open(_Found f) async {
    setState(() => _connecting = f.id);
    final messenger = ScaffoldMessenger.of(context), navigator = Navigator.of(context);
    messenger.clearSnackBars();
    String? message;
    try {
      if (!demo) await UniversalBle.stopScan();
      final link = demo ? await DemoLink.connect() : await BleLink.connect(f.id);
      final client = await GatewayClient.open(link, demo ? [List.filled(32, 0)] : setupKeys());
      message = await navigator.push<String>(MaterialPageRoute(builder: (_) => SetupPage(client: client, name: f.name)));
      await client.close();
    } on GatewayException catch (e) {
      message = e.message;
    } on StateError catch (e) {
      message = e.message;
    } catch (_) {
      message = 'Could not connect. Move closer to the gateway and try again.';
    }
    if (!mounted) return;
    if (message != null) messenger.showSnackBar(SnackBar(content: Text(message), duration: const Duration(seconds: 6)));
    setState(() {
      _connecting = null;
      _scanning = false;
      if (!demo) _found.clear();
    });
    await _scan();
  }

  @override
  Widget build(BuildContext context) {
    final list = _found.values.toList()..sort((a, b) => a.name.compareTo(b.name));
    final text = Theme.of(context).textTheme;
    return Scaffold(
      appBar: AppBar(title: const Text('Gateway setup')),
      body: Column600(children: [
        if (_problem != null)
          Text(_problem!, style: text.bodyLarge)
        else ...[
          Text(list.isEmpty ? 'Looking for gateways…' : 'Choose a gateway', style: text.titleLarge),
          const SizedBox(height: 8),
          Text('Plug the gateway in. Its ring pulses blue while it can be set up, for 5 minutes after it starts.', style: text.bodyMedium),
          const SizedBox(height: 16),
          if (list.isEmpty) const LinearProgressIndicator(),
        ],
        for (final f in list)
          Card(
            child: ListTile(
              title: Text(f.name),
              subtitle: Text(f.rssi > -60 ? 'Very close' : f.rssi > -80 ? 'Nearby' : 'Further away'),
              trailing: _connecting == f.id
                  ? const SizedBox.square(dimension: 24, child: CircularProgressIndicator(strokeWidth: 3))
                  : const Icon(Icons.chevron_right),
              enabled: _connecting == null || _connecting == f.id,
              onTap: _connecting == null ? () => _open(f) : null,
            ),
          ),
      ]),
    );
  }
}
