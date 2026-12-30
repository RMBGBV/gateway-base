/// The setup keys this build can use, one per product, given at build time with
/// --dart-define-from-file. Separate several keys with commas.
List<List<int>> setupKeys() {
  const all = String.fromEnvironment('SETUP_KEY');
  final keys = [
    for (final k in all.split(','))
      if (RegExp(r'^[0-9a-f]{64}$').hasMatch(k)) [for (var i = 0; i < 64; i += 2) int.parse(k.substring(i, i + 2), radix: 16)],
  ];
  if (keys.isEmpty) throw StateError('Built without a setup key, see README.md');
  return keys;
}
