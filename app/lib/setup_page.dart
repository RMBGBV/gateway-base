import 'dart:async';

import 'package:flutter/material.dart';

import 'client.dart';
import 'main.dart';

typedef Json = Map<String, dynamic>;

const _linkNames = {'ppp0': 'mobile network', 'wlan0': 'Wi-Fi', 'eth0': 'Ethernet'};
const _firstLink = {'lte': 'ppp0', 'wifi': 'wlan0', 'ethernet': 'eth0'};

/// Sets up one connected gateway. Pops with a message for the previous page.
class SetupPage extends StatefulWidget {
  const SetupPage({super.key, required this.client, required this.name});
  final GatewayClient client;
  final String name;
  @override
  State<SetupPage> createState() => _SetupPageState();
}

class _SetupPageState extends State<SetupPage> {
  final _name = TextEditingController(), _ssid = TextEditingController(), _password = TextEditingController();
  final _texts = <String, TextEditingController>{}; // the product's own text settings
  final _wifiForm = GlobalKey<FormState>(), _productForm = GlobalKey<FormState>();
  Json? _status;
  String _mode = 'lte';
  String? _busy; // what is running now; one action at a time
  String? _problem, _done;
  String? _last; // the action that _problem and _done are about
  List<Json>? _devices, _networks;
  String? _devicesFor; // the setting that _devices was searched for
  Timer? _poll;
  bool _left = false;

  Json get _config => _status!['config'] as Json;
  Json get _uplink => _status!['uplink'] as Json;
  bool get _online => _uplink['online'] == true;
  Json get _ring => _config['ring'] as Json;
  Json get _values => _config['fields'] as Json;
  Json get _product => _status!['product'] as Json;
  List<Json> get _fields => (_product['fields'] as List).cast<Json>();
  String get _title => _status?['name'] as String? ?? widget.name;

  @override
  void initState() {
    super.initState();
    widget.client.closed.then((_) => _leave('The connection to ${widget.name} was closed.'));
    _refresh().then((_) {
      if (!mounted || _status == null) return;
      setState(() {
        _name.text = _config['name'] as String;
        for (final f in _fields.where((f) => f['type'] == 'text')) {
          _texts[f['key'] as String] = TextEditingController(text: _values[f['key']] as String? ?? '');
        }
        _mode = _config['uplink'] as String;
      });
    });
    _poll = Timer.periodic(const Duration(seconds: 3), (_) {
      if (_busy == null) _refresh();
    });
  }

  @override
  void dispose() {
    _poll?.cancel();
    for (final c in [_name, _ssid, _password, ..._texts.values]) {
      c.dispose();
    }
    super.dispose();
  }

  void _leave(String message) {
    if (_left || !mounted) return;
    _left = true;
    Navigator.of(context).popUntil((r) => r is! PopupRoute);
    Navigator.of(context).pop(message);
  }

  Future<void> _refresh() async {
    try {
      final s = await widget.client.request('GET', '/v1/status') as Json;
      if (mounted) setState(() => _status = s);
    } on GatewayException catch (e) {
      if (mounted) setState(() => _problem = e.message);
    }
  }

  Future<void> _run(String what, Future<void> Function() action) async {
    if (_busy != null) return;
    setState(() {
      _busy = _last = what;
      _problem = _done = null;
    });
    try {
      await action();
    } on GatewayException catch (e) {
      _problem = e.message;
    }
    if (mounted) setState(() => _busy = null);
  }

  /// Saves some settings; [what] names the control that is busy meanwhile.
  Future<void> _save(String what, Json change, {String? done}) => _run(what, () async {
        await widget.client.request('PATCH', '/v1/config', change);
        await _refresh();
        _done = done;
      });

  Future<void> _findDevices(String field) => _run('find-$field', () async {
        final l = (await widget.client.request('GET', '/v1/ble/devices') as List).cast<Json>();
        _devicesFor = field;
        _devices = [...l.where((d) => d['name'] != null), ...l.where((d) => d['name'] == null)];
      });

  Future<void> _findNetworks() => _run('networks', () async {
        _networks = (await widget.client.request('GET', '/v1/wifi/networks') as List).cast<Json>();
      });

  /// Tries the connection, keeps it if it reaches the internet and otherwise goes back.
  Future<void> _connect() => _run('uplink', () async {
        await widget.client.request('PUT', '/v1/uplink', {
          'mode': _mode,
          if (_mode == 'wifi' && _ssid.text.isNotEmpty) 'wifi': {'ssid': _ssid.text, 'password': _password.text},
        });
        final name = _linkNames[_firstLink[_mode]]!;
        // by the clock: the gateway goes back by itself after 60 seconds
        final t = Stopwatch()..start();
        while (t.elapsed.inSeconds < 35) {
          await Future<void>.delayed(const Duration(seconds: 2));
          await _refresh();
          if (_online && _uplink['active'] == _firstLink[_mode]) {
            await widget.client.request('POST', '/v1/uplink/confirm');
            _password.clear();
            await _refresh();
            _done = '${name[0].toUpperCase()}${name.substring(1)} works and is saved.';
            return;
          }
        }
        await widget.client.request('POST', '/v1/uplink/cancel');
        await _refresh();
        throw GatewayException('No internet through $name. The gateway went back to the old connection.');
      });

  Future<bool> _ask(String title, String text, String action) async =>
      await showDialog<bool>(
        context: context,
        builder: (c) => AlertDialog(
          title: Text(title),
          content: Text(text),
          actions: [
            TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Cancel')),
            FilledButton(onPressed: () => Navigator.pop(c, true), child: Text(action)),
          ],
        ),
      ) ??
      false;

  Future<void> _finish() async {
    if (!await _ask('Finish setup?', 'This closes setup for $_title. To change anything later, unplug it and plug it back in.', 'Finish setup')) return;
    await _run('finish', () async {
      await widget.client.request('POST', '/v1/setup/finish');
      _leave('$_title is ready.');
    });
  }

  Future<void> _restart() async {
    if (!await _ask('Restart $_title?', 'It is back after about 30 seconds, and setup opens again for 5 minutes.', 'Restart')) return;
    await _run('restart', () async {
      await widget.client.request('POST', '/v1/restart');
      _leave('$_title is restarting.');
    });
  }

  Widget _button(String id, String label, VoidCallback onPressed, {String? running, bool filled = true}) {
    final on = _busy == null ? onPressed : null;
    final child = Text(_busy == id ? running ?? label : label);
    return Padding(
      padding: const EdgeInsets.only(top: 16),
      child: Align(
        alignment: Alignment.centerLeft,
        widthFactor: 1,
        child: filled ? FilledButton(onPressed: on, child: child) : OutlinedButton(onPressed: on, child: child),
      ),
    );
  }

  Widget _section(String title, List<Widget> children) => Card(
        margin: const EdgeInsets.only(bottom: 16),
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
            Text(title, style: Theme.of(context).textTheme.titleLarge),
            const SizedBox(height: 12),
            ...children,
          ]),
        ),
      );

  Widget _fact(String k, String v) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 4),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(k),
          const SizedBox(width: 16),
          Expanded(child: Text(v, textAlign: TextAlign.end)),
        ]),
      );

  Widget _statusCard() {
    final hw = _status!['hardware'] as Json, lte = hw['lte'] as Json, thread = hw['thread'] as Json, bat = hw['battery'] as Json;
    final via = _linkNames[_uplink['active']];
    return _section(_online ? 'Online' : 'No internet', [
      Text(_online ? 'Connected through $via${_uplink['usingBackup'] == true ? ', the backup' : ''}.' : 'The gateway cannot reach the internet yet.'),
      const SizedBox(height: 8),
      _fact('Mobile network', [lte['state'], if (lte['present'] == true) ...[?lte['operator'], '${lte['signalPercent']}% signal']].join(', ')),
      _fact('Bluetooth', (hw['bluetooth'] as Json)['powered'] == true ? 'on' : 'not working'),
      _fact('Thread', _config['thread'] == true ? [thread['state'], ?thread['networkName']].join(', ') : 'off'),
      if (bat['present'] == true) _fact('Battery', _config['battery'] == true ? '${bat['percent']}%, ${'${bat['status']}'.toLowerCase()}' : 'off'),
      _fact('Software', '${_status!['version']}'),
      _button('identify', 'Light up this gateway', () => _run('identify', () => widget.client.request('POST', '/v1/identify')), filled: false),
    ]);
  }

  /// The outcome of the last action, next to the control that started it.
  List<Widget> _outcome(bool Function(String) mine) {
    final m = _last != null && mine(_last!) ? _problem ?? _done : null;
    if (m == null) return const [];
    final scheme = Theme.of(context).colorScheme;
    return [
      Padding(
        padding: const EdgeInsets.only(top: 16),
        child: Semantics(
          liveRegion: true,
          child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Icon(_problem == null ? Icons.check_circle : Icons.error, color: _problem == null ? scheme.primary : scheme.error),
            const SizedBox(width: 8),
            Expanded(child: Text(m)),
          ]),
        ),
      ),
    ];
  }

  Widget _switch(String key, String title, String subtitle) => SwitchListTile(
        contentPadding: EdgeInsets.zero,
        title: Text(title),
        subtitle: Text(subtitle),
        value: _config[key] == true,
        onChanged: _busy == null ? (v) => _save(key, {key: v}) : null,
      );

  Widget _generalCard() => _section('General', [
        TextField(
          controller: _name,
          maxLength: 24,
          decoration: InputDecoration(labelText: 'Name', hintText: widget.name, helperText: 'Visible to anyone nearby over Bluetooth'),
        ),
        _button('name', 'Save name', () => _save('name', {'name': _name.text}, done: 'Name saved.'), running: 'Saving…'),
        const SizedBox(height: 12),
        _switch('thread', 'Thread border router', 'Connects Thread devices to the network'),
        if (((_status!['hardware'] as Json)['battery'] as Json)['present'] == true)
          _switch('battery', 'Battery', 'Charges it and keeps the gateway running when unplugged'),
        ..._outcome(const {'name', 'thread', 'battery'}.contains),
      ]);

  static const _colors = {'green': ('Green', Color(0xFF22A565)), 'teal': ('Teal', Color(0xFF14A3A3)), 'white': ('White', Color(0xFFF2F2F2)), 'purple': ('Purple', Color(0xFF9646D2)), 'pink': ('Pink', Color(0xFFE0508C))};

  Widget _ringCard() {
    void set(Json change) => _save('ring', {'ring': {..._ring, ...change}});
    return _section('Light ring', [
      const Text('How the ring looks when everything works. Blue means setup and amber means no internet.'),
      const SizedBox(height: 12),
      Wrap(spacing: 8, runSpacing: 8, children: [
        for (final MapEntry(key: id, value: (label, color)) in _colors.entries)
          ChoiceChip(
            avatar: CircleAvatar(backgroundColor: color),
            showCheckmark: false,
            label: Text(label),
            selected: _ring['color'] == id,
            onSelected: _busy == null ? (_) => set({'color': id}) : null,
          ),
      ]),
      const SizedBox(height: 16),
      SegmentedButton<int>(
        showSelectedIcon: false,
        segments: const [
          ButtonSegment(value: 0, label: Text('Off')),
          ButtonSegment(value: 1, label: Text('Dim')),
          ButtonSegment(value: 2, label: Text('Medium')),
          ButtonSegment(value: 3, label: Text('Bright')),
        ],
        selected: {_ring['brightness'] as int},
        onSelectionChanged: _busy == null ? (v) => set({'brightness': v.first}) : null,
      ),
      ..._outcome((a) => a == 'ring'),
    ]);
  }

  /// Settings that the use case adds; the app does not know what they mean.
  Widget _productCard() => _section(_product['name'] as String, [
        Form(
          key: _productForm,
          child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [for (final f in _fields) ..._field(f)]),
        ),
        if (_texts.isNotEmpty)
          _button('product', 'Save', () {
            if (_productForm.currentState!.validate()) {
              _save('product', {'fields': {for (final e in _texts.entries) e.key: e.value.text.trim()}}, done: 'Saved.');
            }
          }, running: 'Saving…'),
        ..._outcome((a) => a == 'product' || a.startsWith('field-') || a.startsWith('find-')),
      ]);

  List<Widget> _field(Json f) {
    final key = f['key'] as String, label = f['label'] as String, value = _values[key] as String?;
    switch (f['type']) {
      case 'text':
        return [
          TextFormField(
            controller: _texts[key],
            autocorrect: false,
            decoration: InputDecoration(labelText: label, helperText: f['help'] as String?),
            validator: (v) => f['required'] == true && v!.trim().isEmpty ? 'Enter: $label' : null,
          ),
          const SizedBox(height: 16),
        ];
      case 'choice':
        return [
          DropdownButtonFormField<String>(
            initialValue: value,
            decoration: InputDecoration(labelText: label, helperText: f['help'] as String?),
            items: [for (final o in (f['options'] as List).cast<Json>()) DropdownMenuItem(value: o['value'] as String, child: Text(o['label'] as String))],
            onChanged: _busy == null ? (v) => _save('field-$key', {'fields': {key: v}}) : null,
          ),
          const SizedBox(height: 16),
        ];
      case 'bleDevice':
        return [
          Text(label, style: Theme.of(context).textTheme.titleMedium),
          Text(value == null ? 'None selected.' : 'Selected: $value'),
          if (_devicesFor == key) ...[
            for (final d in _devices!)
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(d['name'] as String? ?? 'Unnamed device'),
                subtitle: Text('${d['address']}, ${d['rssi']} dBm'),
                onTap: _busy == null
                    ? () {
                        _devicesFor = null;
                        _save('field-$key', {'fields': {key: d['address']}});
                      }
                    : null,
              ),
            if (_devices!.isEmpty) const Text('No devices found. Switch the device on and hold it close to the gateway.'),
          ],
          _button('find-$key', 'Find devices', () => _findDevices(key), running: 'Searching…', filled: false),
          const SizedBox(height: 16),
        ];
    }
    return const [];
  }

  Widget _uplinkCard() => _section('Connection', [
        RadioGroup<String>(
          groupValue: _mode,
          onChanged: (v) {
            setState(() => _mode = v!);
            if (v == 'wifi' && _networks == null) _findNetworks();
          },
          child: const Column(children: [
            RadioListTile(contentPadding: EdgeInsets.zero, value: 'lte', title: Text('Mobile network'), subtitle: Text('Works anywhere, with the SIM card in the gateway')),
            RadioListTile(contentPadding: EdgeInsets.zero, value: 'wifi', title: Text('Wi-Fi'), subtitle: Text('Mobile network as backup')),
            RadioListTile(contentPadding: EdgeInsets.zero, value: 'ethernet', title: Text('Ethernet cable'), subtitle: Text('Mobile network as backup')),
          ]),
        ),
        if (_mode == 'wifi')
          Form(
            key: _wifiForm,
            child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
              if (_busy == 'networks') const Padding(padding: EdgeInsets.symmetric(vertical: 8), child: LinearProgressIndicator()),
              Wrap(spacing: 8, children: [
                for (final n in (_networks ?? const <Json>[]).take(8))
                  ChoiceChip(label: Text(n['ssid'] as String), selected: _ssid.text == n['ssid'], onSelected: (_) => setState(() => _ssid.text = n['ssid'] as String)),
              ]),
              const SizedBox(height: 12),
              TextFormField(
                controller: _ssid,
                autocorrect: false,
                decoration: const InputDecoration(labelText: 'Wi-Fi name'),
                validator: (v) => v!.isEmpty && _config['uplink'] != 'wifi' ? 'Choose or enter the Wi-Fi name' : null,
              ),
              const SizedBox(height: 12),
              TextFormField(
                controller: _password,
                obscureText: true,
                autocorrect: false,
                enableSuggestions: false,
                decoration: const InputDecoration(labelText: 'Wi-Fi password'),
                validator: (v) => v!.isNotEmpty && v.length < 8 ? 'At least 8 characters' : null,
              ),
            ]),
          ),
        _button('uplink', 'Connect and test', () {
          if (_mode != 'wifi' || _wifiForm.currentState!.validate()) _connect();
        }, running: 'Testing the connection…'),
        ..._outcome(const {'uplink', 'networks'}.contains),
      ]);

  /// What still has to be done before setup is complete.
  String? get _missing {
    for (final f in _fields) {
      if (f['required'] == true && (_values[f['key']] as String? ?? '').isEmpty) return '${f['label']} is still missing.';
    }
    return _online ? null : 'The gateway is not online yet.';
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(title: Text(_title)),
      body: _status == null
          ? Center(child: _problem == null ? const CircularProgressIndicator() : Text(_problem!))
          : Column600(children: [
              _statusCard(),
              if (_fields.isNotEmpty) _productCard(),
              _uplinkCard(),
              _generalCard(),
              _ringCard(),
              _section('Finish', [
                Text(_missing ?? 'Everything is set. Finishing closes setup, so nobody else can change it.'),
                Wrap(spacing: 12, children: [
                  _button('finish', 'Finish setup', _finish, running: 'Finishing…', filled: _missing == null),
                  _button('restart', 'Restart', _restart, filled: false),
                ]),
                ..._outcome(const {'finish', 'restart'}.contains),
              ]),
            ]),
    );
  }
}
