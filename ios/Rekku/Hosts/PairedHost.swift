import Foundation

/// A Mac that this device paired with. The device token is in the Keychain, not here.
struct PairedHost: Codable, Equatable, Identifiable, Sendable {
  /// The HTTPS name of the server, for example `rekku.example.ts.net`.
  var host: String
  /// The ID that `rekku devices` shows for this device.
  var deviceId: String

  var id: String { host }
}
