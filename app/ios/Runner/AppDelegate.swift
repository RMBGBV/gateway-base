import CryptoKit
import Flutter
import UIKit

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    FlutterMethodChannel(
      name: "gateway_setup/cryptokit", binaryMessenger: engineBridge.applicationRegistrar.messenger()
    ).setMethodCallHandler { call, result in
      let args = (call.arguments as? [FlutterStandardTypedData] ?? []).map(\.data)
      do {
        guard let out = try Self.cipher(call.method, args) else { return result(FlutterMethodNotImplemented) }
        result(FlutterStandardTypedData(bytes: out))
      } catch {
        result(FlutterError(code: "cryptokit", message: "\(error)", details: nil))
      }
    }
  }

  /// The app's only encryption, see lib/cipher.dart
  private static func cipher(_ method: String, _ a: [Data]) throws -> Data? {
    switch (method, a.count) {
    case ("newPair", 0):
      let key = Curve25519.KeyAgreement.PrivateKey()
      return key.rawRepresentation + key.publicKey.rawRepresentation
    case ("shared", 2):
      let secret = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: a[0])
        .sharedSecretFromKeyAgreement(with: .init(rawRepresentation: a[1]))
      return secret.withUnsafeBytes { Data($0) }
    case ("seal", 4):
      let box = try ChaChaPoly.seal(a[3], using: .init(data: a[0]), nonce: .init(data: a[1]), authenticating: a[2])
      return box.ciphertext + box.tag
    case ("open", 4):
      let box = try ChaChaPoly.SealedBox(
        nonce: .init(data: a[1]), ciphertext: a[3].dropLast(16), tag: a[3].suffix(16))
      return try ChaChaPoly.open(box, using: .init(data: a[0]), authenticating: a[2])
    default:
      return nil
    }
  }
}
