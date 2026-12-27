import Foundation
import ServiceManagement

enum LaunchAgentState: Equatable, Sendable {
  case enabled
  case requiresApproval
  case notRegistered
  case notFound
}

protocol LaunchAgentControlling: Sendable {
  var status: LaunchAgentState { get }
  /// The plist in the app. launchd can still use an older one, from the time of the registration.
  var definition: Data? { get }
  func register() throws
  func unregister() async throws
  func openSystemSettings()
}

struct SMAppServiceLaunchAgent: LaunchAgentControlling {
  let plistName: String

  init(plistName: String = "com.christianvilen.rekku.server.plist") {
    self.plistName = plistName
  }

  private var service: SMAppService {
    SMAppService.agent(plistName: plistName)
  }

  var status: LaunchAgentState {
    switch service.status {
    case .enabled:
      .enabled
    case .requiresApproval:
      .requiresApproval
    case .notRegistered:
      .notRegistered
    case .notFound:
      .notFound
    @unknown default:
      .notFound
    }
  }

  var definition: Data? {
    try? Data(
      contentsOf: Bundle.main.bundleURL
        .appendingPathComponent("Contents/Library/LaunchAgents/\(plistName)"))
  }

  func register() throws {
    try service.register()
  }

  func unregister() async throws {
    try await service.unregister()
  }

  func openSystemSettings() {
    SMAppService.openSystemSettingsLoginItems()
  }
}

#if DEBUG
  struct MockLaunchAgent: LaunchAgentControlling {
    let status: LaunchAgentState
    let definition: Data? = nil

    init(status: LaunchAgentState = .enabled) {
      self.status = status
    }

    func register() throws {}

    func unregister() async throws {}

    func openSystemSettings() {}
  }
#endif
