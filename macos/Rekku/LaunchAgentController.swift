import ServiceManagement

enum LaunchAgentState: Equatable, Sendable {
  case enabled
  case requiresApproval
  case notRegistered
  case notFound
}

protocol LaunchAgentControlling: Sendable {
  var status: LaunchAgentState { get }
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

    init(status: LaunchAgentState = .enabled) {
      self.status = status
    }

    func register() throws {}

    func unregister() async throws {}

    func openSystemSettings() {}
  }
#endif
