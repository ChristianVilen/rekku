import Foundation
import Synchronization
import Testing

@testable import RekkuMenu

@MainActor
struct RenewOutdatedAgentTests {
  private static let old = Data("old".utf8)
  private static let new = Data("new".utf8)

  private let defaults = MemoryDefaults()

  private func makeModel(_ agent: FakeLaunchAgent) -> MenuBarModel {
    MenuBarModel(
      client: MockControlClient(),
      launchAgent: agent,
      stateDirectory: FileManager.default.temporaryDirectory,
      defaults: defaults
    )
  }

  /// Registers the agent with the old definition, as an earlier version of the app did.
  private func registerOldVersion() async {
    await makeModel(FakeLaunchAgent(status: .notRegistered, definition: Self.old)).startServer()
  }

  @Test func registersAgainWhenTheDefinitionChanged() async {
    await registerOldVersion()
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new)

    await makeModel(agent).renewOutdatedAgent()
    #expect(agent.calls == [.unregister, .register])

    await makeModel(agent).renewOutdatedAgent()
    #expect(agent.calls == [.unregister, .register], "The second start must not do it again.")
  }

  @Test func registersAgainWhenNoDefinitionWasSaved() async {
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new)

    await makeModel(agent).renewOutdatedAgent()

    #expect(agent.calls == [.unregister, .register])
  }

  @Test func leavesAnUnchangedAgentAlone() async {
    await registerOldVersion()
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.old)

    await makeModel(agent).renewOutdatedAgent()

    #expect(agent.calls.isEmpty)
  }

  @Test(arguments: [LaunchAgentState.notRegistered, .requiresApproval])
  func leavesAnAgentThatIsNotOnAlone(status: LaunchAgentState) async {
    let agent = FakeLaunchAgent(status: status, definition: Self.new)

    await makeModel(agent).renewOutdatedAgent()

    #expect(agent.calls.isEmpty)
  }

  @Test func keepsTheErrorWhenUnregisterFails() async {
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new, unregisterFails: true)
    let model = makeModel(agent)

    await model.renewOutdatedAgent()

    #expect(agent.calls == [.unregister])
    #expect(model.errorMessage != nil)
  }

  @Test func startOfARegisteredAgentDoesNotCountAsRenewed() async {
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new)

    await makeModel(agent).startServer()
    await makeModel(agent).renewOutdatedAgent()

    #expect(agent.calls == [.register, .unregister, .register])
  }
}

/// Keeps the values in memory, because a removed suite still leaves a file in ~/Library/Preferences.
private final class MemoryDefaults: UserDefaults, @unchecked Sendable {
  private let values = Mutex<[String: Data]>([:])

  override func data(forKey key: String) -> Data? {
    values.withLock { $0[key] }
  }

  override func set(_ value: Any?, forKey key: String) {
    let data = value as? Data
    values.withLock { $0[key] = data }
  }
}

/// Like SMAppService, it throws when it registers an agent that is registered already.
private final class FakeLaunchAgent: LaunchAgentControlling {
  enum Call {
    case register
    case unregister
  }

  private struct Failure: Error {}

  private struct State {
    var status: LaunchAgentState
    var calls: [Call] = []
  }

  let definition: Data?
  private let unregisterFails: Bool
  private let state: Mutex<State>

  init(status: LaunchAgentState, definition: Data?, unregisterFails: Bool = false) {
    self.definition = definition
    self.unregisterFails = unregisterFails
    state = Mutex(State(status: status))
  }

  var status: LaunchAgentState { state.withLock { $0.status } }
  var calls: [Call] { state.withLock { $0.calls } }

  func register() throws {
    try state.withLock {
      $0.calls.append(.register)
      if $0.status == .enabled { throw Failure() }
      $0.status = .enabled
    }
  }

  func unregister() async throws {
    try state.withLock {
      $0.calls.append(.unregister)
      if unregisterFails { throw Failure() }
      $0.status = .notRegistered
    }
  }

  func openSystemSettings() {}
}
