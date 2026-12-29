import Foundation
import Network
import Observation
import TailscaleKit
import UIKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "tailnet")

enum TailnetState: Equatable {
  case idle
  case starting
  case needsLogin(URL?)
  case needsApproval
  case running
  case signedOut
  case failed(String)

  var blocksConnection: Bool {
    switch self {
    case .needsLogin, .needsApproval, .signedOut, .failed: true
    case .idle, .starting, .running: false
    }
  }

  var waitsForLogin: Bool {
    if case .needsLogin = self { return true }
    return false
  }
}

/// The SOCKS proxy of one Tailscale node, for traffic that cannot use the proxied `URLSession`. A
/// restart of the node makes a new one with another port and another password.
struct TailnetProxy: Equatable, Sendable {
  let id: Int
  let configuration: ProxyConfiguration

  static func == (one: TailnetProxy, other: TailnetProxy) -> Bool {
    one.id == other.id
  }
}

/// Manages the single embedded user-space Tailscale node for Rekku.
///
/// All `TailscaleKit` imports stay inside `ios/Rekku/Tailnet/`. The rest of the app consumes only
/// `TailnetState`, `loginURL`, the proxied `URLSession`, and `proxy`.
@MainActor
@Observable
final class Tailnet {
  enum Failure: LocalizedError {
    case notRunning
    case signedOut
    case needsLogin
    case needsApproval
    case timedOut
    case failed(String)
    case missingStateDirectory
    case invalidLoopbackAddress
    case busStatus(Int)

    var errorDescription: String? {
      switch self {
      case .notRunning: "Tailscale is not running."
      case .signedOut: "Signed out of Tailscale."
      case .needsLogin: "Tailscale sign-in is required."
      case .needsApproval: "This device needs approval on your tailnet."
      case .timedOut: "Timed out waiting for Tailscale."
      case .failed(let message): message
      case .missingStateDirectory: "Could not locate Application Support for Tailscale state."
      case .invalidLoopbackAddress: "Tailscale loopback proxy returned an invalid address."
      case .busStatus(let status): "Tailscale local API returned HTTP \(status)."
      }
    }
  }

  /// A node that `bootNode` made for nothing, with the local API for its logout.
  private struct UnusedNode {
    let node: TailscaleNode
    let loopback: TailscaleNode.LoopbackConfig
  }

  private(set) var state: TailnetState = .idle
  /// `nil` while there is no node. Observe it to notice a restart of the node.
  private(set) var proxy: TailnetProxy?
  let hostname: String

  @ObservationIgnored var onStateChanged: ((_ old: TailnetState, _ new: TailnetState) -> Void)?

  @ObservationIgnored private var generation = 0
  @ObservationIgnored private var node: TailscaleNode?
  @ObservationIgnored private var loopback: TailscaleNode.LoopbackConfig?
  @ObservationIgnored private var proxySessionValue: URLSession?
  @ObservationIgnored private var startTask: Task<UnusedNode?, Never>?
  @ObservationIgnored private var busTask: Task<Void, Never>?
  @ObservationIgnored private var upTask: Task<Void, Never>?
  @ObservationIgnored private var pendingTeardown: Task<Void, Never>?
  @ObservationIgnored private var interactiveLoginRequested = false
  /// `true` when `verifyLoopback` did nothing because of a sign-in. `markRunning` then checks.
  @ObservationIgnored private var needsLoopbackCheck = false
  @ObservationIgnored private var busReceivedNotify = false
  @ObservationIgnored private var restartBackoffCount = 0
  @ObservationIgnored private var runningWaiters:
    [UUID: CheckedContinuation<URLSession, any Error>] = [:]
  @ObservationIgnored private var backgroundWaiters:
    [UUID: CheckedContinuation<URLSession, any Error>] = [:]
  @ObservationIgnored private var loggedNodeRunningForGeneration = -1

  init(hostname: String = Tailnet.defaultHostname()) {
    self.hostname = hostname
  }

  /// Non-nil while the node requires interactive web sign-in and has provided a `BrowseToURL`.
  var loginURL: URL? {
    if case .needsLogin(let url) = state { return url }
    return nil
  }

  /// Whether persistent Tailscale state already exists on disk from a previous sign-in.
  var hasSavedState: Bool {
    guard let dir = try? Self.stateDirectoryURL() else { return false }
    let contents =
      (try? FileManager.default.contentsOfDirectory(atPath: dir.path(percentEncoded: false))) ?? []
    return !contents.isEmpty
  }

  /// Whether the user can trigger "Sign out of Tailscale" from Settings.
  var canSignOut: Bool {
    state != .signedOut && (state != .idle || hasSavedState)
  }

  /// Starts the embedded node if it is not already starting or running.
  func start() {
    switch state {
    case .starting, .running, .needsLogin, .needsApproval:
      return
    case .idle, .signedOut, .failed:
      break
    }

    // A node whose `up()` failed is still there.
    let teardown = tearDownNode()
    let currentGen = generation
    restartBackoffCount = 0
    setState(.starting)

    startTask = Task { [weak self] in
      await self?.bootNode(generation: currentGen, after: teardown)
    }
  }

  /// Ensures the node is running and returns the proxied `URLSession`.
  /// Starts the node if it is idle or signed out, and suspends until the node reaches `.running`.
  func waitForProxySession() async throws -> URLSession {
    try Task.checkCancellation()
    if state == .running, let session = proxySessionValue {
      return session
    }
    if state == .idle || state == .signedOut || isFailed {
      start()
    }
    let waiterID = UUID()
    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { continuation in
        if state == .running, let session = proxySessionValue {
          continuation.resume(returning: session)
          return
        }
        if state == .signedOut {
          continuation.resume(throwing: Failure.signedOut)
          return
        }
        runningWaiters[waiterID] = continuation
      }
    } onCancel: {
      Task { @MainActor [weak self] in
        self?.cancelWaiter(waiterID)
      }
    }
  }

  /// Fails immediately when interactive auth is needed, probes the loopback listener, and enforces
  /// `timeout`.
  func waitForProxySessionForBackground(timeout: Duration) async throws -> URLSession {
    try Task.checkCancellation()
    let deadline = ContinuousClock.now + timeout
    guard ContinuousClock.now < deadline else {
      throw Failure.timedOut
    }

    switch state {
    case .signedOut: throw Failure.signedOut
    case .needsLogin: throw Failure.needsLogin
    case .needsApproval: throw Failure.needsApproval
    case .running:
      if let currentLoopback = loopback, proxySessionValue != nil {
        let currentGen = generation
        let probeError = await Self.probeLocalAPI(loopback: currentLoopback)
        try Task.checkCancellation()
        if !Self.isDeadLoopbackError(probeError, includeTimeout: true) {
          if state == .running, self.generation == currentGen, let session = proxySessionValue {
            return session
          }
        } else {
          guard ContinuousClock.now < deadline else {
            throw Failure.timedOut
          }
          restartBackoffCount = 0
          restartNode(generation: currentGen)
        }
      }
    case .idle, .starting, .failed:
      break
    }

    guard ContinuousClock.now < deadline else {
      throw Failure.timedOut
    }

    switch state {
    case .signedOut: throw Failure.signedOut
    case .needsLogin: throw Failure.needsLogin
    case .needsApproval: throw Failure.needsApproval
    case .running:
      if let session = proxySessionValue {
        return session
      }
    case .idle, .failed:
      start()
    case .starting:
      break
    }

    guard ContinuousClock.now < deadline else {
      throw Failure.timedOut
    }

    let waiterID = UUID()
    let timeoutTask = Task { @MainActor [weak self] in
      try? await Task.sleep(until: deadline)
      guard !Task.isCancelled else { return }
      self?.failBackgroundWaiter(waiterID, with: Failure.timedOut)
    }
    defer { timeoutTask.cancel() }

    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { continuation in
        if Task.isCancelled {
          continuation.resume(throwing: CancellationError())
          return
        }
        switch state {
        case .running:
          if let session = proxySessionValue {
            continuation.resume(returning: session)
            return
          }
        case .signedOut:
          continuation.resume(throwing: Failure.signedOut)
          return
        case .needsLogin:
          continuation.resume(throwing: Failure.needsLogin)
          return
        case .needsApproval:
          continuation.resume(throwing: Failure.needsApproval)
          return
        case .failed(let message):
          continuation.resume(throwing: Failure.failed(message))
          return
        case .idle, .starting:
          break
        }
        backgroundWaiters[waiterID] = continuation
      }
    } onCancel: {
      timeoutTask.cancel()
      Task { @MainActor [weak self] in
        self?.failBackgroundWaiter(waiterID, with: CancellationError())
      }
    }
  }

  /// Logs out the current node, closes it, and deletes its persistent state directory.
  /// Any subsequent `start()` waits for this teardown to finish before creating a new node.
  func signOut() {
    tearDownNode(signsOut: true)
    restartBackoffCount = 0
    failWaiters(with: Failure.signedOut)
    setState(.signedOut)
  }

  /// Takes the current node out of use and closes it, also a node that `bootNode` still makes. Two
  /// nodes must not share the state directory, so the next `bootNode` must wait for the returned
  /// task.
  @discardableResult
  private func tearDownNode(signsOut: Bool = false) -> Task<Void, Never> {
    let oldNode = node
    let oldLoopback = loopback
    let oldStart = startTask
    let previousTeardown = pendingTeardown

    generation += 1
    startTask?.cancel()
    startTask = nil
    busTask?.cancel()
    busTask = nil
    // TailscaleNode.close() can return while up() is still blocked (tailscale#21167).
    // Cancel our handle and do not await the old upTask.
    upTask?.cancel()
    upTask = nil
    proxySessionValue?.invalidateAndCancel()

    node = nil
    loopback = nil
    proxySessionValue = nil
    proxy = nil
    interactiveLoginRequested = false
    needsLoopbackCheck = false

    let teardown = Task {
      await previousTeardown?.value
      let unused = await oldStart?.value
      for (node, loopback) in [(oldNode, oldLoopback), (unused?.node, unused?.loopback)] {
        guard let node else { continue }
        if signsOut, let loopback {
          await Self.postLocalAPI(endpoint: "logout", timeout: 5, loopback: loopback)
        }
        await Self.close(node)
      }
      guard signsOut else { return }
      do {
        let dir = try Self.stateDirectoryURL()
        if FileManager.default.fileExists(atPath: dir.path(percentEncoded: false)) {
          try FileManager.default.removeItem(at: dir)
        }
        logger.notice("Signed out of Tailscale and deleted state directory.")
      } catch {
        logger.error(
          "Could not remove Tailscale state directory: \(error.localizedDescription, privacy: .public)"
        )
      }
    }
    pendingTeardown = teardown
    return teardown
  }

  private nonisolated static func close(_ node: TailscaleNode) async {
    await Task.detached { try? await node.close() }.value
  }

  /// Requests a fresh interactive login URL if the node needs login and none is currently loaded.
  func refreshLoginURLIfNeeded() {
    guard case .needsLogin(nil) = state, let loopback else { return }
    let currentGen = generation
    interactiveLoginRequested = true
    Task {
      await Self.postLocalAPI(endpoint: "login-interactive", timeout: 15, loopback: loopback)
      if self.generation == currentGen {
        logger.notice("Requested interactive Tailscale login URL.")
      }
    }
  }

  /// Restarts the node if iOS took back its loopback listener while the app was suspended.
  /// The IPN bus watch does not notice when its own connection stays open.
  func verifyLoopback() {
    guard let loopback else { return }
    // A new node would need a new login page, and the owner can be on the page of this one.
    guard loginURL == nil else {
      needsLoopbackCheck = true
      return
    }
    let currentGen = generation
    Task {
      let error = await Self.probeLocalAPI(loopback: loopback)
      guard self.generation == currentGen, Self.isDeadLoopbackError(error) else { return }
      restartNode(generation: currentGen)
    }
  }

  // MARK: - State & Startup

  private var isFailed: Bool {
    if case .failed = state { return true }
    return false
  }

  private func setState(_ newState: TailnetState) {
    let old = state
    guard old != newState else { return }
    state = newState
    switch newState {
    case .needsLogin: failBackgroundWaiters(with: Failure.needsLogin)
    case .needsApproval: failBackgroundWaiters(with: Failure.needsApproval)
    case .signedOut: failBackgroundWaiters(with: Failure.signedOut)
    case .failed(let message): failBackgroundWaiters(with: Failure.failed(message))
    case .idle, .starting, .running: break
    }
    onStateChanged?(old, newState)
  }

  /// Returns the node that it made when `tearDownNode` ran in the meantime. The teardown then closes
  /// it.
  private func bootNode(
    generation currentGen: Int, after teardown: Task<Void, Never>
  ) async -> UnusedNode? {
    await teardown.value
    guard !Task.isCancelled, self.generation == currentGen else { return nil }

    do {
      let stateDir = try Self.prepareStateDirectory()
      let config = Configuration(
        hostName: hostname,
        path: stateDir.path(percentEncoded: false),
        authKey: nil,
        controlURL: kDefaultControlURL,
        ephemeral: false)

      let createdNode = try await Task.detached(priority: .userInitiated) {
        try TailscaleNode(config: config, logger: TailscaleLogSink())
      }.value

      logger.notice(
        "Tailscale node started (sinceLaunchMs=\(LaunchClock.elapsedMilliseconds(), privacy: .public))"
      )

      let session: URLSession
      let loopbackConfig: TailscaleNode.LoopbackConfig
      do {
        // Also after a sign-out, because the logout needs the loopback listener.
        (session, loopbackConfig) = try await Self.makeProxySession(for: createdNode)
      } catch {
        await Self.close(createdNode)
        throw error
      }

      guard !Task.isCancelled, self.generation == currentGen else {
        session.invalidateAndCancel()
        return UnusedNode(node: createdNode, loopback: loopbackConfig)
      }

      self.node = createdNode
      self.loopback = loopbackConfig
      self.proxySessionValue = session
      self.proxy = Self.makeProxy(loopback: loopbackConfig, id: currentGen)

      busTask?.cancel()
      busTask = Task { [weak self] in
        await self?.watchIPNBusLoop(loopback: loopbackConfig, generation: currentGen)
      }

      upTask?.cancel()
      upTask = Task { [weak self] in
        do {
          try await createdNode.up()
          await MainActor.run {
            self?.handleUpCompleted(generation: currentGen)
          }
        } catch {
          await MainActor.run {
            self?.handleUpFailed(error, generation: currentGen)
          }
        }
      }
    } catch {
      guard !Task.isCancelled, self.generation == currentGen else { return nil }
      logger.error(
        "Tailscale node failed to start: \(error.localizedDescription, privacy: .public)")
      failWaiters(with: error)
      setState(.failed(error.localizedDescription))
    }
    return nil
  }

  private func handleUpCompleted(generation currentGen: Int) {
    guard self.generation == currentGen else { return }
    markRunning(generation: currentGen)
  }

  private func handleUpFailed(_ error: any Error, generation currentGen: Int) {
    guard self.generation == currentGen else { return }
    logger.error("Tailscale node up() failed: \(error.localizedDescription, privacy: .public)")
    if state != .running {
      failWaiters(with: error)
      setState(.failed(error.localizedDescription))
    }
  }

  private func markRunning(generation currentGen: Int) {
    guard self.generation == currentGen else { return }
    interactiveLoginRequested = false

    if needsLoopbackCheck, let loopback {
      Task {
        let error = await Self.probeLocalAPI(loopback: loopback)
        guard self.generation == currentGen else { return }
        needsLoopbackCheck = false
        if Self.isDeadLoopbackError(error) {
          restartNode(generation: currentGen)
        } else {
          markRunning(generation: currentGen)
        }
      }
      return
    }

    if loggedNodeRunningForGeneration != currentGen {
      loggedNodeRunningForGeneration = currentGen
      logger.notice(
        "Tailscale node running (sinceLaunchMs=\(LaunchClock.elapsedMilliseconds(), privacy: .public))"
      )
    }

    setState(.running)

    if let session = proxySessionValue {
      let waiters = runningWaiters
      runningWaiters.removeAll()
      for continuation in waiters.values {
        continuation.resume(returning: session)
      }
      let bgWaiters = backgroundWaiters
      backgroundWaiters.removeAll()
      for continuation in bgWaiters.values {
        continuation.resume(returning: session)
      }
    }
  }

  // MARK: - IPN Bus Watch

  private nonisolated static let busWatchMask: Ipn.NotifyWatchOpt = [.initialState, .noPrivateKeys]
  private nonisolated static let busWatchTimeout: TimeInterval = 60 * 60 * 24 * 7

  private func watchIPNBusLoop(
    loopback: TailscaleNode.LoopbackConfig,
    generation currentGen: Int
  ) async {
    var consecutiveFailures = 0

    while !Task.isCancelled && self.generation == currentGen {
      busReceivedNotify = false
      var streamError: (any Error)?
      do {
        try await Self.streamIPNBus(
          loopback: loopback,
          onNotify: { [weak self] notify in
            await MainActor.run {
              guard let self, self.generation == currentGen else { return }
              self.busReceivedNotify = true
              self.restartBackoffCount = 0
              self.handleNotify(notify, generation: currentGen)
            }
          })
      } catch is CancellationError {
        break
      } catch {
        streamError = error
      }

      if Task.isCancelled || self.generation != currentGen { break }

      if let streamError {
        logger.info(
          "Tailscale IPN bus stream ended: \(streamError.localizedDescription, privacy: .public)."
        )
      } else {
        logger.info("Tailscale IPN bus stream ended.")
      }

      if busReceivedNotify {
        // An established stream dropped (for example, on app suspension). Try the
        // loopback listener again before assuming iOS reclaimed the socket.
        consecutiveFailures = 1
      } else {
        consecutiveFailures += 1
        if Self.isDeadLoopbackError(streamError) || consecutiveFailures >= 2 {
          restartNode(generation: currentGen)
          return
        }
      }

      // Also after a stream that delivered a notify: each new stream sends one at once, so a
      // stream that keeps closing right after it would otherwise spin with no pause.
      try? await Task.sleep(for: .milliseconds(250))
    }
  }

  /// Closes the current node (preserving its state directory) and boots a fresh one.
  /// Used when iOS reclaims the node's loopback listening sockets while the app is suspended.
  private func restartNode(generation currentGen: Int) {
    guard self.generation == currentGen, state != .signedOut else { return }

    let teardown = tearDownNode()
    let newGen = generation

    let backoffSeconds =
      restartBackoffCount == 0 ? 0 : min(1 << min(restartBackoffCount - 1, 4), 15)
    restartBackoffCount += 1

    logger.notice(
      "Tailscale loopback listener stopped responding; restarting node (backoffSeconds=\(backoffSeconds, privacy: .public))."
    )
    setState(.starting)

    startTask = Task { [weak self] in
      if backoffSeconds > 0 {
        try? await Task.sleep(for: .seconds(backoffSeconds))
      }
      return await self?.bootNode(generation: newGen, after: teardown)
    }
  }

  private nonisolated static func isDeadLoopbackError(
    _ error: (any Error)?, includeTimeout: Bool = false
  ) -> Bool {
    guard let error else { return false }
    if let urlError = error as? URLError {
      if urlError.code == .cannotConnectToHost { return true }
      if includeTimeout && urlError.code == .timedOut { return true }
    }
    let nsError = error as NSError
    return nsError.domain == NSPOSIXErrorDomain
      && nsError.code == Int(POSIXErrorCode.ECONNREFUSED.rawValue)
  }

  private func handleNotify(_ notify: Ipn.Notify, generation currentGen: Int) {
    guard self.generation == currentGen else { return }

    if let errMsg = notify.ErrMessage, !errMsg.isEmpty {
      logger.error("Tailscale backend error: \(errMsg, privacy: .public)")
    }

    if let rawURL = notify.BrowseToURL, let url = URL(string: rawURL) {
      logger.notice("Tailscale interactive login required.")
      if state != .running {
        setState(.needsLogin(url))
      }
    }

    if notify.LoginFinished != nil {
      interactiveLoginRequested = false
      if case .needsLogin = state {
        setState(.starting)
      }
    }

    if let ipnState = notify.State {
      let wasRunning = (state == .running)
      switch ipnState {
      case .Running:
        markRunning(generation: currentGen)
      case .NeedsLogin:
        setState(.needsLogin(loginURL))
        if wasRunning, loginURL == nil, !interactiveLoginRequested, let loopback {
          // On initial startup tsnet already runs StartLoginInteractive; only trigger it here
          // when an already-running node transitions to NeedsLogin (for example, key expiry).
          interactiveLoginRequested = true
          Task {
            await Self.postLocalAPI(endpoint: "login-interactive", timeout: 15, loopback: loopback)
          }
        }
      case .NeedsMachineAuth:
        setState(.needsApproval)
      case .Starting:
        if state != .running {
          setState(.starting)
        }
      case .Stopped, .NoState, .InUseOtherUser:
        if wasRunning {
          setState(.starting)
        }
      @unknown default:
        break
      }
    }
  }

  // MARK: - Waiters

  private func cancelWaiter(_ id: UUID) {
    guard let continuation = runningWaiters.removeValue(forKey: id) else { return }
    continuation.resume(throwing: CancellationError())
  }

  private func failWaiters(with error: any Error) {
    let waiters = runningWaiters
    runningWaiters.removeAll()
    for continuation in waiters.values {
      continuation.resume(throwing: error)
    }
    failBackgroundWaiters(with: error)
  }

  private func failBackgroundWaiter(_ id: UUID, with error: any Error) {
    guard let continuation = backgroundWaiters.removeValue(forKey: id) else { return }
    continuation.resume(throwing: error)
  }

  private func failBackgroundWaiters(with error: any Error) {
    let waiters = backgroundWaiters
    backgroundWaiters.removeAll()
    for continuation in waiters.values {
      continuation.resume(throwing: error)
    }
  }

  // MARK: - Nonisolated Networking & Storage Helpers

  private static func defaultHostname() -> String {
    UIDevice.current.userInterfaceIdiom == .pad ? "rekku-ipad" : "rekku-iphone"
  }

  private nonisolated static func stateDirectoryURL() throws -> URL {
    guard
      let appSupport = FileManager.default.urls(
        for: .applicationSupportDirectory, in: .userDomainMask
      ).first
    else {
      throw Failure.missingStateDirectory
    }
    return appSupport.appending(path: "Tailscale", directoryHint: .isDirectory)
  }

  private nonisolated static func prepareStateDirectory() throws -> URL {
    var dir = try stateDirectoryURL()
    let path = dir.path(percentEncoded: false)
    let attributes: [FileAttributeKey: Any] = [
      .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication
    ]
    try FileManager.default.createDirectory(
      at: dir, withIntermediateDirectories: true, attributes: attributes)
    try FileManager.default.setAttributes(attributes, ofItemAtPath: path)

    var resourceValues = URLResourceValues()
    resourceValues.isExcludedFromBackup = true
    try dir.setResourceValues(resourceValues)
    return dir
  }

  private nonisolated static func makeProxySession(
    for node: TailscaleNode
  ) async throws -> (URLSession, TailscaleNode.LoopbackConfig) {
    let config = URLSessionConfiguration.ephemeral
    let loopback = try await config.proxyVia(node)
    config.proxyConfigurations = config.proxyConfigurations.map { proxyConfig in
      var updated = proxyConfig
      updated.allowFailover = false
      return updated
    }
    // Raise URLSession's default 60 s request timeout so idle proxied connections stay open
    // (tailscale/tailscale#21220 hits the same default on the IPN bus watch).
    config.timeoutIntervalForRequest = busWatchTimeout
    config.timeoutIntervalForResource = busWatchTimeout
    return (URLSession(configuration: config), loopback)
  }

  private nonisolated static func makeProxy(
    loopback: TailscaleNode.LoopbackConfig, id: Int
  ) -> TailnetProxy? {
    guard let ip = loopback.ip, let port = loopback.port,
      let endpointPort = NWEndpoint.Port(String(port))
    else { return nil }
    var configuration = ProxyConfiguration(
      socksv5Proxy: .hostPort(host: NWEndpoint.Host(ip), port: endpointPort))
    configuration.applyCredential(username: "tsnet", password: loopback.proxyCredential)
    // Without the node, a load must fail and not go around the tailnet.
    configuration.allowFailover = false
    return TailnetProxy(id: id, configuration: configuration)
  }

  private nonisolated static func localAPIRequest(
    loopback: TailscaleNode.LoopbackConfig,
    endpoint: String,
    method: String,
    queryItems: [URLQueryItem]? = nil,
    timeout: TimeInterval
  ) throws -> URLRequest {
    guard let ip = loopback.ip, let port = loopback.port else {
      throw Failure.invalidLoopbackAddress
    }
    var components = URLComponents()
    components.scheme = "http"
    components.host = ip
    components.port = port
    components.path = "/localapi/v0/\(endpoint)"
    components.queryItems = queryItems
    guard let url = components.url else {
      throw Failure.invalidLoopbackAddress
    }

    var request = URLRequest(url: url, timeoutInterval: timeout)
    request.httpMethod = method
    let basicAuth = Data("tsnet:\(loopback.localAPIKey)".utf8).base64EncodedString()
    request.setValue("Basic \(basicAuth)", forHTTPHeaderField: "Authorization")
    request.setValue("localapi", forHTTPHeaderField: "Sec-Tailscale")
    return request
  }

  private nonisolated static func streamIPNBus(
    loopback: TailscaleNode.LoopbackConfig,
    onNotify: @escaping @Sendable (Ipn.Notify) async -> Void
  ) async throws {
    let request = try localAPIRequest(
      loopback: loopback,
      endpoint: "watch-ipn-bus",
      method: "GET",
      queryItems: [URLQueryItem(name: "mask", value: String(busWatchMask.rawValue))],
      timeout: busWatchTimeout)

    let config = URLSessionConfiguration.ephemeral
    config.timeoutIntervalForRequest = busWatchTimeout
    config.timeoutIntervalForResource = busWatchTimeout
    let session = URLSession(configuration: config)
    defer { session.invalidateAndCancel() }

    let (bytes, response) = try await session.bytes(for: request)
    guard let http = response as? HTTPURLResponse else {
      throw Failure.busStatus(0)
    }
    guard (200..<300).contains(http.statusCode) else {
      throw Failure.busStatus(http.statusCode)
    }

    let decoder = JSONDecoder()
    for try await line in bytes.lines {
      if Task.isCancelled { break }
      guard !line.isEmpty, let data = line.data(using: .utf8) else { continue }
      do {
        let notify = try decoder.decode(Ipn.Notify.self, from: data)
        await onNotify(notify)
      } catch {
        logger.debug(
          "Could not decode IPN notify: \(error.localizedDescription, privacy: .public)")
      }
    }
  }

  private nonisolated static func probeLocalAPI(
    loopback: TailscaleNode.LoopbackConfig
  ) async -> (any Error)? {
    do {
      let request = try localAPIRequest(
        loopback: loopback,
        endpoint: "status",
        method: "GET",
        queryItems: [URLQueryItem(name: "peers", value: "false")],
        timeout: 2)
      let config = URLSessionConfiguration.ephemeral
      config.timeoutIntervalForRequest = 2
      let session = URLSession(configuration: config)
      defer { session.invalidateAndCancel() }
      _ = try await session.data(for: request)
      return nil
    } catch {
      return error
    }
  }

  private nonisolated static func postLocalAPI(
    endpoint: String,
    timeout: TimeInterval,
    loopback: TailscaleNode.LoopbackConfig
  ) async {
    guard
      let request = try? localAPIRequest(
        loopback: loopback,
        endpoint: endpoint,
        method: "POST",
        timeout: timeout)
    else { return }
    let config = URLSessionConfiguration.ephemeral
    config.timeoutIntervalForRequest = timeout
    let session = URLSession(configuration: config)
    defer { session.invalidateAndCancel() }
    do {
      _ = try await session.data(for: request)
    } catch {
      logger.info(
        "Tailscale local API POST /\(endpoint, privacy: .public) failed: \(error.localizedDescription, privacy: .public)"
      )
    }
  }
}

private struct TailscaleLogSink: LogSink {
  #if DEBUG
    var logFileHandle: Int32? = STDOUT_FILENO
  #else
    var logFileHandle: Int32? = -1
  #endif

  func log(_ message: String) {
    logger.debug("\(message, privacy: .public)")
  }
}
