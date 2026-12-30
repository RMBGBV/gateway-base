// The whole setup against `gatewayd -demo -product testdata/product.json`. Run with --dart-define=DEMO=true.
// ignore_for_file: avoid_print
import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:gateway_setup/main.dart';
import 'package:integration_test/integration_test.dart';

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('a gateway can be set up', (t) async {
    t.view.physicalSize = const Size(1170, 2532);
    t.view.devicePixelRatio = 3;
    addTearDown(t.view.reset);
    final root = GlobalKey();
    await t.pumpWidget(RepaintBoundary(key: root, child: const SetupApp()));
    Future<void> until(Finder f, [int seconds = 15]) async {
      for (var i = 0; i < seconds * 10 && f.evaluate().isEmpty; i++) {
        await t.pump(const Duration(milliseconds: 100));
      }
      if (f.evaluate().isEmpty) print('ON SCREEN ${find.byType(Text, skipOffstage: false).evaluate().map((e) => (e.widget as Text).data).toList()}');
      expect(f, findsWidgets);
    }

    Future<void> tap(String s) async {
      final f = find.text(s).last;
      await t.pump(const Duration(milliseconds: 400)); // let earlier scrolling end
      await Scrollable.ensureVisible(f.evaluate().single, alignment: .5);
      await t.pump(const Duration(milliseconds: 400));
      await t.tap(f);
      await t.pump(const Duration(milliseconds: 100));
    }

    Future<void> shot(String name) async {
      await t.pump(const Duration(milliseconds: 500));
      final img = await (root.currentContext!.findRenderObject()! as RenderRepaintBoundary).toImage(pixelRatio: 1.5);
      final f = File('${Directory.systemTemp.path}/$name.png');
      f.writeAsBytesSync((await img.toByteData(format: ui.ImageByteFormat.png))!.buffer.asUint8List());
      print('SHOT ${f.path}');
    }

    WidgetController.hitTestWarningShouldBeFatal = true;
    await until(find.text('Gateway DEMO'));
    await shot('1-find');
    await tap('Gateway DEMO');
    await until(find.text('Online'));
    await shot('2-status');
    expect(find.text('Site ID is still missing.', skipOffstage: false), findsOneWidget);
    expect(find.textContaining(RegExp('study|patient|wearable', caseSensitive: false), skipOffstage: false), findsNothing);

    Future<void> enter(Finder f, String v) async {
      await t.pump(const Duration(milliseconds: 400));
      await Scrollable.ensureVisible(f.evaluate().single, alignment: .5);
      await t.pump(const Duration(milliseconds: 400));
      await t.tap(f);
      await t.pump(const Duration(milliseconds: 300));
      await t.enterText(f, v);
      await t.pump(const Duration(milliseconds: 300));
    }

    Future<void> idle() => until(find.byWidgetPredicate((w) => w is Switch && w.onChanged != null, skipOffstage: false));
    await enter(find.widgetWithText(TextFormField, 'Site ID'), 'not valid');
    await tap('Save');
    await until(find.text('Site ID is not valid'));
    await enter(find.widgetWithText(TextFormField, 'Site ID'), 'SITE-1');
    await tap('Save');
    await until(find.text('Saved.'));
    await tap('Find devices');
    await until(find.text('Sensor 0042'));
    await shot('3-devices');
    await tap('Sensor 0042');
    await until(find.text('Selected: C0:11:22:33:44:55'));
    await idle();

    await enter(find.widgetWithText(TextField, 'Name'), 'Front desk');
    await tap('Save name');
    await until(find.text('Name saved.'));
    await idle();
    await tap('Thread border router');
    await until(find.textContaining('leader', skipOffstage: false));
    await idle();
    await tap('Battery');
    await until(find.textContaining('54%', skipOffstage: false));
    await idle();
    await tap('Purple');
    await idle();
    await tap('Medium');
    await idle();
    await shot('4-ring');

    await tap('Wi-Fi');
    await until(find.text('Office'));
    await tap('Office');
    final pw = find.widgetWithText(TextFormField, 'Wi-Fi password');
    await enter(pw, 'wrongpassword');
    await shot('5-wifi');
    await tap('Connect and test');
    await until(find.textContaining('check the Wi-Fi password', skipOffstage: false));
    await enter(pw, 'goodpassword');
    expect(t.widget<EditableText>(find.descendant(of: pw, matching: find.byType(EditableText))).controller.text, 'goodpassword');
    await tap('Connect and test');
    await until(find.text('Wi-Fi works and is saved.'), 12);
    expect(find.text('Connected through Wi-Fi.', skipOffstage: false), findsOneWidget);
    await shot('6-works');
    await until(find.text('Connect and test', skipOffstage: false));

    await tap('Finish setup');
    await until(find.text('Finish setup?'));
    expect(find.textContaining('Front desk'), findsWidgets);
    await shot('7-finish');
    await tap('Finish setup');
    await until(find.text('Front desk is ready.'));
    await t.pump(const Duration(seconds: 1));
    await tap('Gateway DEMO');
    await until(find.textContaining('Setup is closed'));
    print('RESULT flow ok');
  });
}
