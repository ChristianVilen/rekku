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

  /// Why the node cannot run now. `nil` while it runs, starts, or did not start yet.
  var failure: Tailnet.Failure? {
    switch self {
    case .needsLogin: .needsLogin
    case .needsApproval: .needsApproval
    case .signedOut: .signedOut
    case .failed(let message): .failed(message)
    case .idle, .starting, .running: nil
    }
  }

  var blocksConnection: Bool { failure != nil }

  var needsOwner: Bool {
    switch self {
    case .needsLogin, .needsApproval: true
    case .idle, .starting, .running, .signedOut, .failed: false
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
/// All `TailscaleKit` imports stay inside `ios/Rekku/Tailnet/`.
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

  /// A caller that waits for the proxied `URLSession`.
  private struct Waiter {
    let continuation: CheckedContinuation<URLSession, any Error>
    /// `false` to wait on while the owner signs in or approves the device.
    let failsIfOwnerMustAct: Bool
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
  @ObservationIgnored private var restartBackoffCount = 0
  @ObservationIgnored private var waiters: [UUID: Waiter] = [:]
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
    guard let dir = try? TailscaleLocalAPI.stateDirectoryURL() else { return false }
    let contents =
      (try? FileManager.default.contentsOfDirectory(atPath: dir.path(percentEncoded: false))) ?? []
    return !contents.isEmpty
  }

  /// Whether the user can trigger "Sign out of Tailscale" from Settings.
  var canSignOut: Bool {
    state != .signedOut && (state != .idle || hasSavedState)
  }

  /// Starts the node if it is idle, signed out, or failed.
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

  /// Returns the proxied `URLSession` when the node runs, also after a sign-in or an approval by the
  /// owner. Starts the node if it is idle, signed out, or failed.
  func waitForProxySession() async throws -> URLSession {
    try Task.checkCancellation()
    start()
    return try await waitForSession(failsIfOwnerMustAct: false)
  }

  /// Like `waitForProxySession`, but fails after `timeout`, and at once when the node is signed out
  /// or the owner must act. Restarts a running node whose loopback listener does not answer.
  func waitForProxySessionForBackground(timeout: Duration) async throws -> URLSession {
    let deadline = ContinuousClock.now + timeout
    func checkTime() throws {
      try Task.checkCancellation()
      guard ContinuousClock.now < deadline else { throw Failure.timedOut }
    }

    try checkTime()
    if state == .running, let loopback {
      let currentGen = generation
      let probeError = await TailscaleLocalAPI.probeLocalAPI(loopback: loopback, timeout: 0.6)
      let isDead = TailscaleLocalAPI.isDeadLoopbackError(probeError, includeTimeout: true)
      try Task.checkCancellation()
      // Also after the deadline, because the probe can take longer than the time that was left.
      if !isDead, state == .running, generation == currentGen, let session = proxySessionValue {
        return session
      }
      try checkTime()
      if isDead { restartNode(generation: currentGen, resetBackoff: true) }
    }

    if state != .signedOut { start() }
    return try await waitForSession(failsIfOwnerMustAct: true, until: deadline)
  }

  /// Logs out the current node, closes it, and deletes its persistent state directory.
  /// Any subsequent `start()` waits for this teardown to finish before creating a new node.
  func signOut() {
    tearDownNode(signsOut: true)
    restartBackoffCount = 0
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
          await TailscaleLocalAPI.postLocalAPI(endpoint: "logout", timeout: 5, loopback: loopback)
        }
        await TailscaleLocalAPI.close(node)
      }
      guard signsOut else { return }
      do {
        let dir = try TailscaleLocalAPI.stateDirectoryURL()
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

  /// Requests a fresh interactive login URL if the node needs login and none is currently loaded.
  func refreshLoginURLIfNeeded() {
    guard case .needsLogin(nil) = state, let loopback else { return }
    let currentGen = generation
    interactiveLoginRequested = true
    Task {
      await TailscaleLocalAPI.postLocalAPI(
        endpoint: "login-interactive", timeout: 15, loopback: loopback)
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
      let error = await TailscaleLocalAPI.probeLocalAPI(loopback: loopback)
      guard self.generation == currentGen, TailscaleLocalAPI.isDeadLoopbackError(error) else {
        return
      }
      restartNode(generation: currentGen)
    }
  }

  // MARK: - State & Startup

  private func setState(_ newState: TailnetState) {
    let old = state
    guard old != newState else { return }
    state = newState
    resolveWaiters()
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
      let stateDir = try TailscaleLocalAPI.prepareStateDirectory()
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
        (session, loopbackConfig) = try await TailscaleLocalAPI.makeProxySession(for: createdNode)
      } catch {
        await TailscaleLocalAPI.close(createdNode)
        throw error
      }

      guard !Task.isCancelled, self.generation == currentGen else {
        session.invalidateAndCancel()
        return UnusedNode(node: createdNode, loopback: loopbackConfig)
      }

      self.node = createdNode
      self.loopback = loopbackConfig
      self.proxySessionValue = session
      self.proxy = TailscaleLocalAPI.makeProxy(loopback: loopbackConfig, id: currentGen)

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
      setState(.failed(error.localizedDescription))
    }
  }

  private func markRunning(generation currentGen: Int) {
    guard self.generation == currentGen else { return }
    interactiveLoginRequested = false

    if needsLoopbackCheck, let loopback {
      Task {
        let error = await TailscaleLocalAPI.probeLocalAPI(loopback: loopback)
        guard self.generation == currentGen else { return }
        needsLoopbackCheck = false
        if TailscaleLocalAPI.isDeadLoopbackError(error) {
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
  }

  // MARK: - IPN Bus Watch

  private func watchIPNBusLoop(
    loopback: TailscaleNode.LoopbackConfig,
    generation currentGen: Int
  ) async {
    var consecutiveFailures = 0

    while !Task.isCancelled && self.generation == currentGen {
      let (busReceivedNotify, streamError) = await TailscaleLocalAPI.streamIPNBus(
        loopback: loopback,
        onNotify: { [weak self] notify in
          await MainActor.run {
            guard let self, self.generation == currentGen else { return }
            self.restartBackoffCount = 0
            self.handleNotify(notify, generation: currentGen)
          }
        })

      if streamError is CancellationError { break }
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
        if TailscaleLocalAPI.isDeadLoopbackError(streamError) || consecutiveFailures >= 2 {
          restartNode(generation: currentGen)
          return
        }
      }

      // Also after a stream that delivered a notify: each new stream sends one at once, so a
      // stream that keeps closing right after it would otherwise spin with no pause.
      try? await Task.sleep(for: .milliseconds(250))
    }
  }

  /// Closes the node, keeps its state directory, and starts a new node after a wait that grows with
  /// each restart. For loopback sockets that iOS closed while the app was suspended, and for an IPN
  /// bus that fails two times in a row.
  private func restartNode(generation currentGen: Int, resetBackoff: Bool = false) {
    guard self.generation == currentGen, state != .signedOut else { return }

    if resetBackoff {
      restartBackoffCount = 0
    }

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
            await TailscaleLocalAPI.postLocalAPI(
              endpoint: "login-interactive", timeout: 15, loopback: loopback)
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

  private func waitForSession(
    failsIfOwnerMustAct: Bool, until deadline: ContinuousClock.Instant? = nil
  ) async throws -> URLSession {
    let id = UUID()
    let timeoutTask = deadline.map { deadline in
      Task { [weak self] in
        try? await Task.sleep(until: deadline)
        self?.resumeWaiter(id, with: .failure(Failure.timedOut))
      }
    }
    defer { timeoutTask?.cancel() }

    return try await withTaskCancellationHandler {
      try await withCheckedThrowingContinuation { continuation in
        waiters[id] = Waiter(continuation: continuation, failsIfOwnerMustAct: failsIfOwnerMustAct)
        resolveWaiters()
      }
    } onCancel: {
      Task { @MainActor [weak self] in
        self?.resumeWaiter(id, with: .failure(CancellationError()))
      }
    }
  }

  /// Resumes the waiters for which `state` is an answer.
  private func resolveWaiters() {
    for (id, waiter) in waiters {
      if state == .running, let session = proxySessionValue {
        resumeWaiter(id, with: .success(session))
      } else if let failure = state.failure, waiter.failsIfOwnerMustAct || !state.needsOwner {
        resumeWaiter(id, with: .failure(failure))
      }
    }
  }

  private func resumeWaiter(_ id: UUID, with result: Result<URLSession, any Error>) {
    waiters.removeValue(forKey: id)?.continuation.resume(with: result)
  }

  private static func defaultHostname() -> String {
    UIDevice.current.userInterfaceIdiom == .pad ? "rekku-ipad" : "rekku-iphone"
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
