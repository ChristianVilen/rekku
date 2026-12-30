import Foundation

/// Single live instances shared between `AppModel` and background entry points
/// (notification actions and Live Activity intents).
@MainActor
final class LiveServices {
  static let shared = LiveServices()

  let hosts: HostStore
  let tailnet: Tailnet
  let unsentTexts = UnsentTexts(backing: .persistent(.standard))
  let backgroundActions: BackgroundActionSender

  init() {
    let keychain = Keychain(service: Bundle.main.bundleIdentifier ?? "com.christianvilen.rekku")
    let hosts = HostStore(backing: .persistent(.standard, keychain))
    let tailnet = Tailnet()
    self.hosts = hosts
    self.tailnet = tailnet
    self.backgroundActions = BackgroundActionSender(
      hosts: hosts, tailnet: tailnet, unsentTexts: unsentTexts)
  }
}
