import AppKit
import Darwin
import Foundation
import Observation

enum ServerState: Equatable {
  case stopped
  case requiresApproval
  /// The link signs the server in to Tailscale. It is there only if the server waits for that.
  case starting(signIn: URL?)
  case notResponding
  case running
}

@MainActor
@Observable
final class MenuBarModel {
  /// Keep in sync with logToFile in server/cmd/rekku/logfile.go.
  static let logFile = FileManager.default.homeDirectoryForCurrentUser
    .appendingPathComponent("Library/Logs/Rekku/server.log")

  private static let registeredAgentKey = "registeredLaunchAgent"
  /// Set from before a renewal unregisters the agent until the agent is registered again.
  private static let renewingAgentKey = "renewingLaunchAgent"

  private enum AgentChange {
    case starting
    case stopping
  }

  private let client: any ControlClientProtocol
  private let launchAgent: any LaunchAgentControlling
  private let stateDirectory: URL
  private let defaults: UserDefaults

  private(set) var serverStatus: ServerStatus?
  private(set) var awake: AwakeStatus?
  private(set) var devices: [PairedDevice] = []
  private(set) var pairCode: PairCode?
  private(set) var agentState: LaunchAgentState
  private(set) var isLoading = false
  /// Stays until the next action, so that a refresh does not hide why an action failed.
  private var actionError: String?
  private var fetchError: String?
  private var agentChange: AgentChange?
  private var isNotResponding = false

  @ObservationIgnored private var refreshGeneration: UInt64 = 0
  @ObservationIgnored private var activeRefreshes = 0
  @ObservationIgnored private var isMonitoring = false
  @ObservationIgnored private var directorySource: (any DispatchSourceFileSystemObject)?
  @ObservationIgnored private var debounceRefreshTask: Task<Void, Never>?
  @ObservationIgnored private var manualExpiryTask: Task<Void, Never>?
  @ObservationIgnored private var followUpTask: Task<Void, Never>?

  var serverState: ServerState {
    if let serverStatus {
      return serverStatus.isStarting ? .starting(signIn: serverStatus.signInURL) : .running
    }
    if agentChange == .starting {
      return .starting(signIn: nil)
    }
    if isNotResponding {
      return .notResponding
    }
    return agentState == .requiresApproval ? .requiresApproval : .stopped
  }

  var errorMessage: String? {
    actionError ?? fetchError
  }

  var isServerRunning: Bool {
    serverState == .running
  }

  /// True while the app starts or stops the server.
  var isChangingAgent: Bool {
    agentChange != nil
  }

  init(
    client: any ControlClientProtocol = UnixControlClient(),
    launchAgent: any LaunchAgentControlling = SMAppServiceLaunchAgent(),
    stateDirectory: URL = UnixControlClient.defaultStateDirectory(),
    defaults: UserDefaults = .standard
  ) {
    self.client = client
    self.launchAgent = launchAgent
    self.stateDirectory = stateDirectory
    self.defaults = defaults
    self.agentState = launchAgent.status
  }

  #if DEBUG
    init(
      client: any ControlClientProtocol,
      launchAgent: any LaunchAgentControlling,
      serverStatus: ServerStatus?,
      awake: AwakeStatus?,
      devices: [PairedDevice],
      pairCode: PairCode? = nil,
      stateDirectory: URL = UnixControlClient.defaultStateDirectory()
    ) {
      self.client = client
      self.launchAgent = launchAgent
      self.stateDirectory = stateDirectory
      self.defaults = .standard
      self.serverStatus = serverStatus
      self.awake = awake
      self.devices = devices
      self.pairCode = pairCode
      self.agentState = launchAgent.status
    }
  #endif

  func startMonitoring() {
    guard !isMonitoring else { return }
    isMonitoring = true
    startDirectoryWatcher()
    Task { [weak self] in
      await self?.refresh()
      await self?.renewOutdatedAgent()
    }
  }

  func refresh() async {
    beginLoading()
    defer { endLoading() }
    await fetchState()
  }

  private func fetchState() async {
    let generation = bumpGeneration()
    agentState = launchAgent.status
    do {
      let status = try await client.status()
      guard generation == refreshGeneration else { return }
      if isMonitoring && directorySource == nil {
        startDirectoryWatcher()
      }
      if status.isStarting {
        clearServerState()
        serverStatus = status
        scheduleFollowUp()
        return
      }

      async let fetchedAwake = client.awakeStatus()
      async let fetchedDevices = client.devices()
      let (awakeStatus, deviceList) = try await (fetchedAwake, fetchedDevices)
      guard generation == refreshGeneration else { return }
      serverStatus = status
      awake = awakeStatus
      devices = deviceList
      isNotResponding = false
      fetchError = nil

      if let existingCode = pairCode, existingCode.expires <= Date() {
        pairCode = nil
      }
      updateManualExpiryTimer()
    } catch {
      guard generation == refreshGeneration else { return }
      if !handleNoAnswer(error) {
        clearServerState()
        isNotResponding = true
        fetchError = error.localizedDescription
        scheduleFollowUp()
      }
    }
  }

  func startServer() async {
    guard agentChange == nil else { return }
    actionError = nil
    agentChange = .starting
    beginLoading()
    defer {
      agentChange = nil
      endLoading()
    }

    do {
      try launchAgent.register()
      defaults.set(launchAgent.definition, forKey: Self.registeredAgentKey)
    } catch {
      // An agent that is registered already throws too. It can still have old settings.
      guard launchAgent.status == .enabled else {
        agentState = launchAgent.status
        actionError = error.localizedDescription
        return
      }
    }
    defaults.set(false, forKey: Self.renewingAgentKey)
    agentState = launchAgent.status
    if agentState == .requiresApproval {
      return
    }
    let deadline = ContinuousClock.now + .seconds(15)
    while ContinuousClock.now < deadline {
      if (try? await client.status()) != nil {
        break
      }
      try? await Task.sleep(for: .milliseconds(250))
    }

    await refresh()
  }

  func stopServer() async {
    guard agentChange == nil else { return }
    defaults.set(false, forKey: Self.renewingAgentKey)
    await unregisterAgent()
  }

  private func unregisterAgent() async {
    agentState = launchAgent.status
    guard agentState == .enabled else { return }

    actionError = nil
    agentChange = .stopping
    beginLoading()
    defer {
      agentChange = nil
      endLoading()
    }

    do {
      try await launchAgent.unregister()
      agentState = launchAgent.status
      clearServerState()
    } catch {
      agentState = launchAgent.status
      actionError = error.localizedDescription
      return
    }

    await refresh()
  }

  /// Registers a server that is on again if an update changed its plist, because launchd keeps the
  /// settings from the time of the registration. Also completes a renewal that failed or was cut
  /// off after the agent was unregistered.
  func renewOutdatedAgent() async {
    guard agentChange == nil else { return }
    switch launchAgent.status {
    case .enabled:
      guard let definition = launchAgent.definition,
        definition != defaults.data(forKey: Self.registeredAgentKey)
      else { return }
      defaults.set(true, forKey: Self.renewingAgentKey)
      await unregisterAgent()
      guard launchAgent.status != .enabled else { return }
    case .notRegistered, .notFound:
      guard defaults.bool(forKey: Self.renewingAgentKey) else { return }
    case .requiresApproval:
      return
    }
    await startServer()
  }

  func startPairing() async {
    actionError = nil
    do {
      pairCode = try await client.pair()
    } catch {
      handleFailure(error)
    }
  }

  func dismissPairing() {
    pairCode = nil
  }

  func removeDevice(_ id: String) async {
    let generation = bumpGeneration()
    actionError = nil
    do {
      try await client.removeDevice(id: id)
      guard generation == refreshGeneration else { return }
      await refresh()
    } catch {
      guard generation == refreshGeneration else { return }
      handleFailure(error)
    }
  }

  func setAwake(seconds: Int) async {
    let generation = bumpGeneration()
    actionError = nil
    do {
      let updated = try await client.setAwake(seconds: seconds)
      guard generation == refreshGeneration else { return }
      awake = updated
      updateManualExpiryTimer()
    } catch {
      guard generation == refreshGeneration else { return }
      handleFailure(error)
    }
  }

  func turnOffAwake() async {
    let generation = bumpGeneration()
    actionError = nil
    do {
      let updated = try await client.awakeOff()
      guard generation == refreshGeneration else { return }
      awake = updated
      updateManualExpiryTimer()
    } catch {
      guard generation == refreshGeneration else { return }
      handleFailure(error)
    }
  }

  func openLoginItems() {
    launchAgent.openSystemSettings()
  }

  func showLog() {
    if !NSWorkspace.shared.open(Self.logFile) {
      actionError = "There is no log yet at \(Self.logFile.path)."
    }
  }

  private func handleFailure(_ error: any Error) {
    if !handleNoAnswer(error) {
      actionError = error.localizedDescription
    }
  }

  /// Clears the old state if the server did not answer at all, and reports whether that is so.
  private func handleNoAnswer(_ error: any Error) -> Bool {
    let error = error as? ControlError
    guard error == .notRunning || error == .timedOut else { return false }
    clearServerState()
    // launchd keeps the server of an enabled agent running, so it must answer.
    isNotResponding = error == .timedOut || agentState == .enabled
    if isNotResponding {
      scheduleFollowUp()
    }
    return true
  }

  /// Looks again soon, because nothing tells the app that the server is ready.
  private func scheduleFollowUp() {
    guard isMonitoring else { return }
    followUpTask?.cancel()
    followUpTask = Task { [weak self] in
      try? await Task.sleep(for: .seconds(3))
      guard !Task.isCancelled else { return }
      await self?.fetchState()
    }
  }

  private func bumpGeneration() -> UInt64 {
    refreshGeneration &+= 1
    return refreshGeneration
  }

  private func beginLoading() {
    activeRefreshes += 1
    isLoading = true
  }

  private func endLoading() {
    activeRefreshes = max(0, activeRefreshes - 1)
    isLoading = activeRefreshes > 0
  }

  private func startDirectoryWatcher() {
    guard directorySource == nil else { return }
    let fd = Darwin.open(stateDirectory.path, O_EVTONLY)
    guard fd >= 0 else { return }

    let source = DispatchSource.makeFileSystemObjectSource(
      fileDescriptor: fd,
      eventMask: [.write, .rename, .delete],
      queue: .main
    )
    source.setEventHandler { [weak self] in
      Task { @MainActor [weak self] in
        self?.scheduleDebouncedRefresh()
      }
    }
    source.setCancelHandler {
      _ = Darwin.close(fd)
    }
    directorySource = source
    source.resume()
  }

  private func scheduleDebouncedRefresh() {
    debounceRefreshTask?.cancel()
    debounceRefreshTask = Task { [weak self] in
      try? await Task.sleep(for: .milliseconds(200))
      guard !Task.isCancelled, let self else { return }
      await self.refresh()
    }
  }

  private func updateManualExpiryTimer() {
    manualExpiryTask?.cancel()
    manualExpiryTask = nil

    guard isMonitoring, let manualUntil = awake?.manualUntil else { return }
    let delay = manualUntil.timeIntervalSinceNow + 1
    guard delay > 0 else { return }

    manualExpiryTask = Task { [weak self] in
      try? await Task.sleep(for: .seconds(delay))
      guard !Task.isCancelled, let self else { return }
      await self.refresh()
    }
  }

  private func clearServerState() {
    serverStatus = nil
    awake = nil
    devices = []
    pairCode = nil
    isNotResponding = false
    fetchError = nil
    updateManualExpiryTimer()
  }
}
