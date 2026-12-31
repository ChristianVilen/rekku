import Foundation
import Network
import Observation
import RekkuProtocol
import UIKit
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "app")

enum PairingState: Equatable {
  case idle
  case inProgress(host: String)
  case failed(String)
}

/// The paired Mac, the pairing flow, and the connection to the Mac. It connects while the app is
/// active, and connects again when the network changes. The connection stays for a short time in the
/// background.
@MainActor
@Observable
final class AppModel {
  let hosts: HostStore
  let push: PushManager
  let liveActivity: LiveActivityManager
  let tailnet: Tailnet?
  let unsentTexts: UnsentTexts
  private(set) var connection: ServerConnection?
  /// The connection of the second chat, when iPad shows two side by side.
  private(set) var secondaryConnection: ServerConnection?
  /// Sends the actions of all chats over `connection`. The second socket closes with its chat,
  /// so it cannot carry them.
  private(set) var actions: ActionOutbox?
  private(set) var drafts: DraftStore?
  private(set) var newAgent: NewAgentModel?
  private(set) var handOver: HandOverModel?
  /// The images of the chats of the paired Mac.
  private(set) var images: ImageStore?
  private(set) var pairing = PairingState.idle
  /// A pairing link from outside the app that waits for the owner's answer.
  private(set) var pairingQuestion: PairingLink?
  /// A link or a notification tap that the UI must open. The connected screen opens it when it
  /// is ready and then resets this.
  var pendingLink: PanelLink?
  /// Non-nil when the in-app Safari sheet should open for Tailscale sign-in.
  var presentedSignInURL: SignInURL?

  @ObservationIgnored private let makePairingSession: @MainActor () async throws -> URLSession
  @ObservationIgnored private let makeTransport:
    @MainActor (PairedHost, String) async throws -> any ServerTransport
  @ObservationIgnored private let makeImageTransport:
    @MainActor (PairedHost, String) async throws -> any ImageTransport
  @ObservationIgnored private let imageFiles: ImageFileCache
  @ObservationIgnored private var isActive = false
  @ObservationIgnored private var pathTask: Task<Void, Never>?
  @ObservationIgnored private var pairingTask: Task<Void, Never>?
  @ObservationIgnored private var signInCancelTask: Task<Void, Never>?
  @ObservationIgnored private var backgroundDisconnectTask: Task<Void, Never>?
  @ObservationIgnored private var backgroundTaskID = UIBackgroundTaskIdentifier.invalid
  @ObservationIgnored private var dismissedLoginURL: URL?

  private static let backgroundGraceDuration: Duration = .seconds(15)
  private static let signInCancelGraceDuration: Duration = .seconds(3)
  private static let signOffLimit: Duration = .seconds(3)
  private static let terminateFlushLimit: DispatchTimeInterval = .milliseconds(1500)

  init(
    hosts: HostStore,
    push: PushManager = .memory(),
    liveActivity: LiveActivityManager = .memory(),
    tailnet: Tailnet? = nil,
    unsentTexts: UnsentTexts = UnsentTexts(backing: .memory),
    makePairingSession: @escaping @MainActor () async throws -> URLSession = {
      throw Tailnet.Failure.notRunning
    },
    imageFiles: ImageFileCache = ImageFileCache(),
    makeTransport:
      @escaping @MainActor (PairedHost, _ token: String) async throws ->
      any ServerTransport,
    makeImageTransport:
      @escaping @MainActor (PairedHost, _ token: String) async throws ->
      any ImageTransport
  ) {
    self.hosts = hosts
    self.push = push
    self.liveActivity = liveActivity
    self.tailnet = tailnet
    self.unsentTexts = unsentTexts
    self.makePairingSession = makePairingSession
    self.imageFiles = imageFiles
    self.makeTransport = makeTransport
    self.makeImageTransport = makeImageTransport
    push.onConfigChanged = { [weak self] in self?.sendPushConfig() }
    liveActivity.onConfigChanged = { [weak self] in self?.sendLiveActivityConfig() }
    push.onOpenLink = { [weak self] link in self?.pendingLink = link }
    push.shouldSuppressForegroundBanner = { [weak self] agent in
      guard let self else { return false }
      if self.connection?.state == .connected {
        return true
      }
      if let agent,
        self.connection?.openAgent == agent || self.secondaryConnection?.openAgent == agent
      {
        return true
      }
      return false
    }
    tailnet?.onStateChanged = { [weak self] old, new in
      self?.handleTailnetStateChange(from: old, to: new)
    }
    images = makeImageStore()
    connection = makeConnection()
    drafts = connection.map { DraftStore(connection: $0, imageStore: images) }
    actions = connection.map(ActionOutbox.init(connection:))
    newAgent = makeNewAgent()
    handOver = makeHandOver()
  }

  /// The model for real use: the Keychain, `UserDefaults`, an embedded Tailscale node, and a WebSocket.
  static func live() -> AppModel {
    let services = LiveServices.shared
    let hosts = services.hosts
    let tailnet = services.tailnet
    let model = AppModel(
      hosts: hosts,
      push: .live(),
      liveActivity: .live(),
      tailnet: tailnet,
      unsentTexts: services.unsentTexts,
      makePairingSession: { try await tailnet.waitForProxySession() },
      makeTransport: { host, token in
        let session = try await tailnet.waitForProxySession()
        return try WebSocketTransport(host: host.host, token: token, session: session)
      },
      makeImageTransport: { host, token in
        let session = try await tailnet.waitForProxySession()
        return HTTPImageTransport(host: host.host, token: token, session: session)
      })
    if hosts.hosts.first != nil {
      tailnet.start()
    }
    return model
  }

  var currentHost: PairedHost? { hosts.hosts.first }

  // MARK: - Links

  func handleOpenURL(_ url: URL) {
    if let link = PanelLink(url: url) {
      pendingLink = link
    } else if let link = PairingLink(url: url) {
      askToPair(with: link)
    } else {
      logger.error("Ignored a URL that is not a Rekku link.")
    }
  }

  // MARK: - Pairing

  /// Any app or web page can open a pairing link, so the owner must confirm it. A second link
  /// does not replace an open question, because the owner could then confirm the wrong host.
  private func askToPair(with link: PairingLink) {
    if case .inProgress = pairing { return }
    guard pairingQuestion == nil else {
      logger.notice("Ignored a pairing link because the question for another one is open.")
      return
    }
    pairingQuestion = link
  }

  func cancelPairingQuestion() {
    pairingQuestion = nil
  }

  /// What the window over the app shows. Without a paired Mac, the welcome screen shows the
  /// progress and the failure itself.
  var pairingDialog: PairingDialog? {
    if let pairingQuestion { return .question(pairingQuestion) }
    guard currentHost != nil else { return nil }
    switch pairing {
    case .idle: return nil
    // The window would cover the Tailscale sign-in.
    case .inProgress(let host): return presentedSignInURL == nil ? .progress(host: host) : nil
    case .failed(let message): return .failure(message)
    }
  }

  /// Pairs without a question. Only for a link that the owner scanned, pasted, or confirmed.
  func pair(with link: PairingLink) {
    pairingQuestion = nil
    if case .inProgress = pairing { return }
    pairing = .inProgress(host: link.host)
    dismissedLoginURL = nil
    signInCancelTask?.cancel()
    signInCancelTask = nil
    updateSignInSheet()
    pairingTask?.cancel()
    pairingTask = Task {
      do {
        let session = try await makePairingSession()
        let response = try await PairingClient(session: session).pair(
          link, deviceName: UIDevice.current.name)
        try Task.checkCancellation()
        let host = PairedHost(host: link.host, deviceId: response.deviceId)
        try hosts.replaceAll(with: host, token: response.token)
        pairing = .idle
        pairingTask = nil
        replaceConnection()
      } catch {
        // Who cancelled the task has set `pairing`, and a newer task can run by now.
        guard !Task.isCancelled else { return }
        pairing = .failed(error.localizedDescription)
        pairingTask = nil
      }
    }
  }

  func cancelPairing() {
    guard case .inProgress = pairing else { return }
    stopPairing(as: .idle)
  }

  func dismissPairingFailure() {
    guard case .failed = pairing else { return }
    pairing = .idle
  }

  private func stopPairing(as state: PairingState) {
    signInCancelTask?.cancel()
    signInCancelTask = nil
    pairingTask?.cancel()
    pairingTask = nil
    pairing = state
  }

  /// Deletes the token and the host on this device, and stops the pushes of the Mac if it is
  /// connected. The server keeps the device until `rekku devices rm` removes it. Does not sign out
  /// of Tailscale.
  func unpair() {
    guard currentHost != nil else { return }
    hosts.removeAll()
    replaceConnection()
  }

  // MARK: - Tailscale

  func signInToTailscale() {
    guard let tailnet else { return }
    dismissedLoginURL = nil
    signInCancelTask?.cancel()
    signInCancelTask = nil
    tailnet.start()
    if tailnet.loginURL != nil {
      updateSignInSheet()
    } else {
      tailnet.refreshLoginURLIfNeeded()
    }
  }

  func signOutOfTailscale() {
    guard let tailnet else { return }
    presentedSignInURL = nil
    dismissedLoginURL = nil
    signInCancelTask?.cancel()
    signInCancelTask = nil
    tailnet.signOut()
  }

  func handleSignInSheetDismissed() {
    presentedSignInURL = nil
    guard let pendingURL = tailnet?.loginURL else {
      dismissedLoginURL = nil
      return
    }
    dismissedLoginURL = pendingURL
    if case .inProgress = pairing {
      // Wait briefly before cancelling pairing: the user may have finished web sign-in and
      // tapped Cancel just before the IPN bus reports LoginFinished or Running.
      signInCancelTask?.cancel()
      signInCancelTask = Task { [weak self] in
        try? await Task.sleep(for: Self.signInCancelGraceDuration)
        guard !Task.isCancelled, let self else { return }
        self.signInCancelTask = nil
        guard self.presentedSignInURL == nil, case .inProgress = self.pairing else { return }
        guard case .needsLogin = self.tailnet?.state else { return }
        self.stopPairing(as: .failed("Tailscale sign-in was cancelled."))
      }
    }
  }

  private var shouldPresentSignIn: Bool {
    if currentHost != nil { return true }
    if case .inProgress = pairing { return true }
    return false
  }

  private func updateSignInSheet() {
    guard let url = tailnet?.loginURL else {
      presentedSignInURL = nil
      dismissedLoginURL = nil
      return
    }
    guard shouldPresentSignIn, dismissedLoginURL != url else { return }
    presentedSignInURL = SignInURL(url: url)
  }

  private func handleTailnetStateChange(from old: TailnetState, to new: TailnetState) {
    if !new.waitsForLogin {
      signInCancelTask?.cancel()
      signInCancelTask = nil
    }
    updateSignInSheet()
    if new == .running {
      dismissedLoginURL = nil
      if isActive || isInBackgroundGrace {
        connection?.resume()
        secondaryConnection?.resume()
      }
    } else if new.blocksConnection || old == .running {
      // After a restart of the node, an action that waits can still go out in the grace period.
      if new.blocksConnection { endBackgroundGrace() }
      disconnectAll()
    }
  }

  func ensureSecondaryConnection() -> ServerConnection? {
    if let secondaryConnection { return secondaryConnection }
    guard let secondary = makeConnection(syncPush: false) else { return nil }
    secondaryConnection = secondary
    if isActive, canConnectToServer { secondary.connect() }
    return secondary
  }

  func closeSecondaryConnection() {
    secondaryConnection?.disconnect()
    secondaryConnection = nil
  }

  private var canConnectToServer: Bool {
    guard let tailnet else { return true }
    return !tailnet.state.blocksConnection
  }

  private func replaceConnection() {
    // Both can name an agent of the old Mac.
    pendingLink = nil
    unsentTexts.removeAll()
    liveActivity.endPanels()
    endBackgroundGrace()
    if let connection { signOff(from: connection) }
    closeSecondaryConnection()
    actions?.cancelAll()
    handOver?.cancelAll()
    drafts?.close()
    let imageFiles = imageFiles
    Task { await imageFiles.removeAll() }
    images = makeImageStore()
    connection = makeConnection(syncPush: true)
    drafts = connection.map { DraftStore(connection: $0, imageStore: images) }
    actions = connection.map(ActionOutbox.init(connection:))
    newAgent = makeNewAgent()
    handOver = makeHandOver()
    if isActive, canConnectToServer { connection?.connect() }
  }

  /// Asks the old Mac to send no more pushes to this device, and disconnects. The app does not wait
  /// for it. Without a connection, the old Mac does not get to know.
  private func signOff(from connection: ServerConnection) {
    connection.onConnected = nil
    connection.onAgentsChanged = nil
    guard connection.state == .connected else {
      connection.disconnect()
      return
    }
    var requests = [
      connection.sendPushConfig(
        token: nil, sandbox: push.isSandbox, notifyAlways: push.notifyAlways,
        notifyDone: push.notifyDone)
    ]
    if liveActivity.isSupported {
      requests.append(
        connection.sendLiveActivityConfig(
          token: nil, sandbox: push.isSandbox, enabled: false, panelShown: false))
    }
    for request in requests { logFailure(of: "signOff", request) }
    Task {
      for request in requests { _ = await request.result }
      connection.disconnect()
    }
    Task {
      try? await Task.sleep(for: Self.signOffLimit)
      connection.disconnect()
    }
  }

  private func makeNewAgent() -> NewAgentModel? {
    guard let connection, let actions, let drafts else { return nil }
    return NewAgentModel(connection: connection, outbox: actions, draft: drafts.newAgent)
  }

  private func makeHandOver() -> HandOverModel? {
    guard let connection, let actions, let drafts else { return nil }
    return HandOverModel(connection: connection, outbox: actions, drafts: drafts)
  }

  private func makeImageStore() -> ImageStore? {
    guard let host = currentHost else { return nil }
    let hosts = hosts
    let makeImageTransport = makeImageTransport
    return ImageStore(files: imageFiles) {
      guard let token = try hosts.token(for: host) else { throw Unauthorized() }
      return try await makeImageTransport(host, token)
    }
  }

  private func makeConnection(syncPush: Bool = true) -> ServerConnection? {
    guard let host = currentHost else { return nil }
    let hosts = hosts
    let makeTransport = makeTransport
    let connection = ServerConnection {
      guard let token = try hosts.token(for: host) else { throw Unauthorized() }
      return try await makeTransport(host, token)
    }
    connection.onConnected = { [weak self, weak connection] in
      guard let self, let connection else { return }
      if syncPush {
        sendPushConfig()
        liveActivity.refreshPanels()
        sendLiveActivityConfig()
        drafts?.connectionDidReturn()
      }
      sendAppState(active: isActive, on: connection)
    }
    return connection
  }

  private func sendPushConfig() {
    guard push.isReadyToSync, let connection, connection.state == .connected else { return }
    let task = connection.sendPushConfig(
      token: push.effectiveDeviceToken,
      sandbox: push.isSandbox,
      notifyAlways: push.notifyAlways,
      notifyDone: push.notifyDone)
    logFailure(of: "pushConfig", task)
  }

  private func sendLiveActivityConfig() {
    guard liveActivity.isSupported, let connection, connection.state == .connected else { return }
    let sendsOff = liveActivity.hasUnsentOff
    let task = connection.sendLiveActivityConfig(
      token: liveActivity.token, sandbox: push.isSandbox,
      enabled: liveActivity.enabled && !sendsOff, panelShown: liveActivity.panelShown)
    logFailure(of: "liveActivityConfig", task)
    guard sendsOff else { return }
    // The "on" waits for the answer to the "off". The server reads only the latest value, so an "on"
    // directly behind it could hide the "off".
    Task {
      guard (try? await task.value) != nil else { return }
      liveActivity.offDidArrive()
      if liveActivity.enabled { sendLiveActivityConfig() }
    }
  }

  private func sendAppState(active: Bool, on connection: ServerConnection) {
    guard connection.state == .connected else { return }
    let task = connection.sendAppState(active: active)
    logFailure(of: "appState", task)
  }

  private func logFailure(of name: String, _ task: Task<Void, any Error>) {
    Task {
      do {
        try await task.value
      } catch {
        logger.error(
          "\(name, privacy: .public) failed: \(error.localizedDescription, privacy: .public)")
      }
    }
  }

  private func sendAppStateOnConnectedConnections(active: Bool) {
    for connection in [connection, secondaryConnection] {
      if let connection { sendAppState(active: active, on: connection) }
    }
  }

  // MARK: - Lifecycle

  func sceneBecameActive() {
    isActive = true
    endBackgroundGrace()
    push.refreshAuthorizationStatus()
    if let tailnet {
      if currentHost != nil, tailnet.state != .signedOut {
        tailnet.start()
        updateSignInSheet()
      }
      // Also without a paired Mac, because the next pairing uses the same node.
      tailnet.verifyLoopback()
    }
    if canConnectToServer {
      connection?.resume()
      secondaryConnection?.resume()
    }
    sendAppStateOnConnectedConnections(active: true)
    startWatchingNetwork()
  }

  func sceneEnteredBackground() {
    isActive = false
    pathTask?.cancel()
    pathTask = nil
    drafts?.saveNow()
    sendAppStateOnConnectedConnections(active: false)
    let hasLiveConnection =
      connection?.state == .connected || secondaryConnection?.state == .connected
    // An action can wait for a new socket. The connection keeps trying during the grace period.
    guard hasLiveConnection || actions?.isSendingAny == true else {
      endBackgroundGrace()
      disconnectAll()
      return
    }
    beginBackgroundGrace()
  }

  func applicationWillTerminate() {
    isActive = false
    drafts?.saveNow()
    let group = DispatchGroup()
    let activeConnection: ServerConnection? =
      connection?.state == .connected
      ? connection
      : (secondaryConnection?.state == .connected ? secondaryConnection : nil)
    if let activeConnection {
      group.enter()
      if !activeConnection.sendAppClosedOnTerminate(completion: { group.leave() }) {
        group.leave()
      }
    }
    group.enter()
    if !liveActivity.endPanelsOnTerminate(completion: { group.leave() }) {
      group.leave()
    }
    _ = group.wait(timeout: .now() + Self.terminateFlushLimit)
    endBackgroundGrace()
  }

  private func disconnectAll() {
    connection?.disconnect()
    secondaryConnection?.disconnect()
  }

  private var isInBackgroundGrace: Bool { backgroundTaskID != .invalid }

  private func beginBackgroundGrace() {
    endBackgroundGrace()
    let application = UIApplication.shared
    let taskID = application.beginBackgroundTask(withName: "RekkuBackgroundGrace") { [weak self] in
      MainActor.assumeIsolated {
        self?.finishBackgroundGrace()
      }
    }
    backgroundTaskID = taskID
    guard taskID != .invalid else {
      disconnectAll()
      return
    }
    backgroundDisconnectTask = Task { [weak self] in
      try? await Task.sleep(for: Self.backgroundGraceDuration)
      guard !Task.isCancelled else { return }
      self?.finishBackgroundGrace()
    }
  }

  private func finishBackgroundGrace() {
    endBackgroundGrace()
    guard !isActive else { return }
    disconnectAll()
  }

  private func endBackgroundGrace() {
    backgroundDisconnectTask?.cancel()
    backgroundDisconnectTask = nil
    if backgroundTaskID != .invalid {
      let id = backgroundTaskID
      backgroundTaskID = .invalid
      UIApplication.shared.endBackgroundTask(id)
    }
  }

  private func startWatchingNetwork() {
    guard pathTask == nil else { return }
    pathTask = Task { [weak self] in
      var previous: NWPath?
      for await path in NWPathMonitor() {
        defer { previous = path }
        // The first path is the current one, not a change.
        guard let last = previous, path.status == .satisfied else { continue }
        if last.status != .satisfied || last.availableInterfaces != path.availableInterfaces {
          let regained = last.status != .satisfied
          guard let self, self.canConnectToServer else { continue }
          logger.info(
            "The network changed (regained=\(regained, privacy: .public)). Checking connections.")
          self.connection?.networkDidChange(regainedConnectivity: regained)
          self.secondaryConnection?.networkDidChange(regainedConnectivity: regained)
        }
      }
    }
  }
}
