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
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new, failing: .unregister)
    let model = makeModel(agent)

    await model.renewOutdatedAgent()

    #expect(agent.calls == [.unregister])
    #expect(model.errorMessage != nil)
  }

  @Test func keepsTheErrorOfAFailedRenewalWhenTheMenuOpens() async {
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new, failing: .register)
    let model = makeModel(agent)

    await model.renewOutdatedAgent()
    await model.refresh()
    #expect(model.errorMessage != nil)

    agent.failing = nil
    await model.startServer()
    #expect(model.errorMessage == nil)
  }

  @Test func triesAFailedRenewalAgainAtTheNextLaunch() async {
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new, failing: .register)
    await makeModel(agent).renewOutdatedAgent()
    await makeModel(agent).renewOutdatedAgent()
    #expect(agent.calls == [.unregister, .register, .register])

    agent.failing = nil
    await makeModel(agent).renewOutdatedAgent()
    #expect(agent.status == .enabled)

    await makeModel(agent).renewOutdatedAgent()
    #expect(agent.calls == [.unregister, .register, .register, .register])
  }

  @Test(arguments: [FakeLaunchAgent.Call.register, .unregister])
  fileprivate func leavesAServerThatTheUserStoppedAfterAFailedRenewalAlone(
    failing: FakeLaunchAgent.Call
  ) async {
    let agent = FakeLaunchAgent(status: .enabled, definition: Self.new, failing: failing)
    let model = makeModel(agent)
    await model.renewOutdatedAgent()
    agent.failing = nil
    if agent.status != .enabled {
      await model.startServer()
    }
    await model.stopServer()
    let calls = agent.calls

    await makeModel(agent).renewOutdatedAgent()

    #expect(agent.status == .notRegistered)
    #expect(agent.calls == calls)
  }

  @Test func leavesAServerThatTheUserTurnedOffInLoginItemsAlone() async {
    await makeModel(FakeLaunchAgent(status: .enabled, definition: Self.new, failing: .register))
      .renewOutdatedAgent()
    let agent = FakeLaunchAgent(status: .requiresApproval, definition: Self.new)

    await makeModel(agent).renewOutdatedAgent()

    #expect(agent.calls.isEmpty)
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
  private let flags = Mutex<[String: Bool]>([:])

  override func data(forKey key: String) -> Data? {
    values.withLock { $0[key] }
  }

  override func set(_ value: Any?, forKey key: String) {
    let data = value as? Data
    values.withLock { $0[key] = data }
  }

  override func bool(forKey key: String) -> Bool {
    flags.withLock { $0[key] ?? false }
  }

  override func set(_ value: Bool, forKey key: String) {
    flags.withLock { $0[key] = value }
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
    var failing: Call?
    var calls: [Call] = []
  }

  let definition: Data?
  private let state: Mutex<State>

  init(status: LaunchAgentState, definition: Data?, failing: Call? = nil) {
    self.definition = definition
    state = Mutex(State(status: status, failing: failing))
  }

  var status: LaunchAgentState { state.withLock { $0.status } }
  var calls: [Call] { state.withLock { $0.calls } }
  /// The call that throws.
  var failing: Call? {
    get { state.withLock { $0.failing } }
    set { state.withLock { $0.failing = newValue } }
  }

  func register() throws {
    try state.withLock {
      $0.calls.append(.register)
      if $0.status == .enabled || $0.failing == .register { throw Failure() }
      $0.status = .enabled
    }
  }

  func unregister() async throws {
    try state.withLock {
      $0.calls.append(.unregister)
      if $0.failing == .unregister { throw Failure() }
      $0.status = .notRegistered
    }
  }

  func openSystemSettings() {}
}
