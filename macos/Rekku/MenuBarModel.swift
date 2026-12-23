import Darwin
import Foundation
import Observation

@MainActor
@Observable
final class MenuBarModel {
  private let client: any ControlClientProtocol
  private let launchAgent: any LaunchAgentControlling
  private let stateDirectory: URL

  private(set) var serverStatus: ServerStatus?
  private(set) var awake: AwakeStatus?
  private(set) var devices: [PairedDevice] = []
  private(set) var pairCode: PairCode?
  private(set) var agentState: LaunchAgentState
  private(set) var isLoading = false
  private(set) var errorMessage: String?

  @ObservationIgnored private var refreshGeneration: UInt64 = 0
  @ObservationIgnored private var activeRefreshes = 0
  @ObservationIgnored private var isMonitoring = false
  @ObservationIgnored private var directorySource: (any DispatchSourceFileSystemObject)?
  @ObservationIgnored private var debounceRefreshTask: Task<Void, Never>?
  @ObservationIgnored private var manualExpiryTask: Task<Void, Never>?

  var isServerRunning: Bool {
    serverStatus != nil
  }

  init(
    client: any ControlClientProtocol = UnixControlClient(),
    launchAgent: any LaunchAgentControlling = SMAppServiceLaunchAgent(),
    stateDirectory: URL = UnixControlClient.defaultStateDirectory()
  ) {
    self.client = client
    self.launchAgent = launchAgent
    self.stateDirectory = stateDirectory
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
      errorMessage: String? = nil,
      stateDirectory: URL = UnixControlClient.defaultStateDirectory()
    ) {
      self.client = client
      self.launchAgent = launchAgent
      self.stateDirectory = stateDirectory
      self.serverStatus = serverStatus
      self.awake = awake
      self.devices = devices
      self.pairCode = pairCode
      self.agentState = launchAgent.status
      self.errorMessage = errorMessage
    }
  #endif

  func startMonitoring() {
    guard !isMonitoring else { return }
    isMonitoring = true
    startDirectoryWatcher()
    Task { [weak self] in
      await self?.refresh()
    }
  }

  func refresh() async {
    let generation = bumpGeneration()
    agentState = launchAgent.status
    beginLoading()
    defer { endLoading() }

    do {
      async let fetchedStatus = client.status()
      async let fetchedAwake = client.awakeStatus()
      async let fetchedDevices = client.devices()

      let (status, awakeStatus, deviceList) = try await (
        fetchedStatus, fetchedAwake, fetchedDevices
      )
      guard generation == refreshGeneration else { return }
      serverStatus = status
      awake = awakeStatus
      devices = deviceList
      errorMessage = nil

      if let existingCode = pairCode, existingCode.expires <= Date() {
        pairCode = nil
      }
      if isMonitoring && directorySource == nil {
        startDirectoryWatcher()
      }
      updateManualExpiryTimer()
    } catch ControlError.notRunning {
      guard generation == refreshGeneration else { return }
      clearServerState()
      errorMessage = nil
    } catch {
      guard generation == refreshGeneration else { return }
      errorMessage = error.localizedDescription
    }
  }

  func startServer() async {
    errorMessage = nil
    beginLoading()
    defer { endLoading() }

    do {
      try launchAgent.register()
      agentState = launchAgent.status
      if agentState == .requiresApproval {
        return
      }
      let deadline = ContinuousClock.now + .seconds(15)
      while ContinuousClock.now < deadline {
        if (try? await client.status()) != nil {
          break
        }
        if ContinuousClock.now >= deadline {
          break
        }
        try? await Task.sleep(for: .milliseconds(250))
      }
    } catch {
      agentState = launchAgent.status
      errorMessage = error.localizedDescription
      return
    }

    await refresh()
  }

  func stopServer() async {
    agentState = launchAgent.status
    guard agentState == .enabled else { return }

    errorMessage = nil
    beginLoading()
    defer { endLoading() }

    do {
      try await launchAgent.unregister()
      agentState = launchAgent.status
      clearServerState()
    } catch {
      agentState = launchAgent.status
      errorMessage = error.localizedDescription
      return
    }

    await refresh()
  }

  func startPairing() async {
    errorMessage = nil
    do {
      pairCode = try await client.pair()
    } catch ControlError.notRunning {
      clearServerState()
    } catch {
      errorMessage = error.localizedDescription
    }
  }

  func dismissPairing() {
    pairCode = nil
  }

  func removeDevice(_ id: String) async {
    let generation = bumpGeneration()
    errorMessage = nil
    do {
      try await client.removeDevice(id: id)
      guard generation == refreshGeneration else { return }
      await refresh()
    } catch ControlError.notRunning {
      guard generation == refreshGeneration else { return }
      clearServerState()
    } catch {
      guard generation == refreshGeneration else { return }
      errorMessage = error.localizedDescription
    }
  }

  func setAwake(seconds: Int) async {
    let generation = bumpGeneration()
    errorMessage = nil
    do {
      let updated = try await client.setAwake(seconds: seconds)
      guard generation == refreshGeneration else { return }
      awake = updated
      updateManualExpiryTimer()
    } catch ControlError.notRunning {
      guard generation == refreshGeneration else { return }
      clearServerState()
    } catch {
      guard generation == refreshGeneration else { return }
      errorMessage = error.localizedDescription
    }
  }

  func turnOffAwake() async {
    let generation = bumpGeneration()
    errorMessage = nil
    do {
      let updated = try await client.awakeOff()
      guard generation == refreshGeneration else { return }
      awake = updated
      updateManualExpiryTimer()
    } catch ControlError.notRunning {
      guard generation == refreshGeneration else { return }
      clearServerState()
    } catch {
      guard generation == refreshGeneration else { return }
      errorMessage = error.localizedDescription
    }
  }

  func openLoginItems() {
    launchAgent.openSystemSettings()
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
    updateManualExpiryTimer()
  }
}
