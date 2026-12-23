import Foundation
import Network
import Observation
import RekkuProtocol
import WebKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "preview")

/// One open preview: the access to the dev server, and the web view with its own store. `close()`
/// throws all of it away.
@MainActor
@Observable
final class PreviewModel {
  enum Phase: Equatable {
    /// Nothing of the page is on the screen yet.
    case opening
    case shown
    case failed(String)
  }

  /// A change of one of these can make the access old or possible again.
  struct Circumstances: Equatable {
    var proxy: TailnetProxy?
    var welcomeCount: Int
    var isReady: Bool
    var isListed: Bool
  }

  let target: PreviewTarget
  @ObservationIgnored let dialogs = PreviewDialogs()
  private(set) var phase = Phase.opening
  /// `nil` until the server opened the port.
  private(set) var page: WKWebView?
  private(set) var isLoading = false
  private(set) var progress = 0.0
  var canGoBack: Bool { hasPagesBefore || isBehindFailure }
  private(set) var canGoForward = false
  private var hasPagesBefore = false
  /// `true` while the web view has a page, also when a later load failed.
  private var hasPage = false
  private var isBehindFailure: Bool {
    if case .failed = phase { hasPage } else { false }
  }

  @ObservationIgnored private let connection: ServerConnection
  /// `nil` in the demo, which has no network.
  @ObservationIgnored private let tailnet: Tailnet?
  @ObservationIgnored private var store: WKWebsiteDataStore?
  /// The proxy that `store` uses.
  @ObservationIgnored private var storeProxy: TailnetProxy?
  @ObservationIgnored private var delegate: PreviewPageDelegate?
  @ObservationIgnored private var observations: [NSKeyValueObservation] = []
  /// The `welcomeCount` of the connection that gave the token.
  @ObservationIgnored private var accessWelcome: Int?
  /// The page to load after a failure.
  @ObservationIgnored private var lastURL: URL?
  /// `true` after a new token for a `403`, until a page loads.
  @ObservationIgnored private var hasRenewedToken = false
  @ObservationIgnored private var lastCrash: ContinuousClock.Instant?
  /// Counts the calls of `open()`.
  @ObservationIgnored private var openCount = 0
  @ObservationIgnored private var isClosed = false

  private static let crashPause: Duration = .seconds(10)
  private static let retryDelay: Duration = .seconds(3)
  /// How long the first page waits for the ports of Chasm.
  private static let maxOpeningTime: Duration = .seconds(20)

  init(target: PreviewTarget, connection: ServerConnection, tailnet: Tailnet?) {
    self.target = target
    self.connection = connection
    self.tailnet = tailnet
  }

  // MARK: - Access

  var circumstances: Circumstances {
    let previews = connection.agent(for: target.agent)?.previews ?? []
    return Circumstances(
      proxy: tailnet?.proxy, welcomeCount: connection.welcomeCount, isReady: connection.isReady,
      isListed: previews.contains { $0.port == target.server.port })
  }

  /// Opens the preview, and later keeps its access alive. It loads the page only when no page
  /// works.
  func update() async {
    if let store, tailnet?.proxy != nil { try? setProxy(on: store) }
    let isPageLoading = page?.isLoading == true
    guard connection.state == .connected else {
      if phase == .opening, !isPageLoading {
        phase = .failed(Self.describe(RequestFailure.notConnected))
      }
      return
    }
    let hasAccess = accessWelcome == connection.welcomeCount
    if hasAccess, phase == .shown || isPageLoading { return }
    await open()
  }

  /// **Reload**, and **Try again** after a failure.
  func reload() {
    hasRenewedToken = false
    if phase == .shown {
      page?.reload()
    } else {
      Task { await open() }
    }
  }

  /// When a link failed, the page with the link is still there with its state.
  func goBack() {
    if isBehindFailure { phase = .shown } else { page?.goBack() }
  }

  func goForward() { page?.goForward() }

  private func open() async {
    guard !isClosed else { return }
    if phase != .shown { phase = .opening }
    openCount += 1
    let count = openCount
    // A newer call takes over.
    var isCurrent: Bool { !isClosed && !Task.isCancelled && openCount == count }
    let deadline = ContinuousClock.now + Self.maxOpeningTime
    while isCurrent {
      let welcome = connection.welcomeCount
      do {
        let access = try await connection.openPreview(of: target.agent, port: target.server.port)
        guard isCurrent else { return }
        try await use(access)
        guard isCurrent else { return }
        accessWelcome = welcome
        if phase == .opening, let lastURL { page?.load(URLRequest(url: lastURL)) }
        return
      } catch {
        guard isCurrent else { return }
        logger.error("openPreview failed: \(error.localizedDescription, privacy: .public)")
        // Just after its start, the server does not have the ports yet.
        let canWait = phase == .shown ? connection.isReady : ContinuousClock.now < deadline
        guard Self.isChasmUnavailable(error), canWait else {
          // A page that works stays. The next change of `circumstances` tries again.
          if phase == .opening { phase = .failed(Self.describe(error)) }
          return
        }
        try? await Task.sleep(for: Self.retryDelay)
      }
    }
  }

  private static func isChasmUnavailable(_ error: any Error) -> Bool {
    guard case RequestFailure.server(let refusal) = error else { return false }
    return refusal.code == .chasmUnavailable
  }

  private func use(_ access: PreviewAccess) async throws {
    guard let url = URL(string: access.url), let origin = PreviewOrigin(url),
      let cookie = Self.makeCookie(host: origin.host, token: access.token)
    else { throw BadAnswer() }
    let store = store ?? .nonPersistent()
    self.store = store
    try setProxy(on: store)
    await store.httpCookieStore.setCookie(cookie)
    guard !isClosed, page == nil else { return }
    lastURL = url
    page = makePage(store: store, origin: origin)
  }

  /// Sets the proxy only when it changed, because this can interrupt what the page loads.
  private func setProxy(on store: WKWebsiteDataStore) throws {
    guard let tailnet else { return }
    guard let proxy = tailnet.proxy else { throw Tailnet.Failure.notRunning }
    guard proxy != storeProxy else { return }
    store.proxyConfigurations = [proxy.configuration]
    storeProxy = proxy
  }

  private static func makeCookie(host: String, token: String) -> HTTPCookie? {
    let cookie = HTTPCookie(properties: [
      .name: "rekku_preview", .value: token, .domain: host, .path: "/", .secure: "TRUE",
      // Foundation has no constant for this key, so check the result.
      HTTPCookiePropertyKey("HttpOnly"): "TRUE",
    ])
    guard let cookie, cookie.isHTTPOnly, cookie.isSecure else { return nil }
    return cookie
  }

  private func makePage(store: WKWebsiteDataStore, origin: PreviewOrigin) -> WKWebView {
    let configuration = WKWebViewConfiguration()
    configuration.websiteDataStore = store
    configuration.allowsInlineMediaPlayback = true
    #if DEBUG
      if tailnet == nil {
        configuration.setURLSchemeHandler(DemoPreviewPages(), forURLScheme: DemoPreviewPages.scheme)
      }
    #endif
    let page = WKWebView(frame: .zero, configuration: configuration)
    let delegate = PreviewPageDelegate(
      origin: origin, address: target.server.address, dialogs: dialogs, model: self)
    self.delegate = delegate
    page.navigationDelegate = delegate
    page.uiDelegate = delegate
    page.allowsBackForwardNavigationGestures = true
    // A link preview would load another site.
    page.allowsLinkPreview = false
    #if DEBUG
      page.isInspectable = true
    #endif
    observations = [
      page.observe(\.isLoading) { [weak self] _, _ in self?.pageDidChange() },
      page.observe(\.estimatedProgress) { [weak self] _, _ in self?.pageDidChange() },
      page.observe(\.canGoBack) { [weak self] _, _ in self?.pageDidChange() },
      page.observe(\.canGoForward) { [weak self] _, _ in self?.pageDidChange() },
    ]
    return page
  }

  /// WebKit changes the properties of a web view on the main thread.
  private nonisolated func pageDidChange() {
    MainActor.assumeIsolated {
      guard let page else { return }
      isLoading = page.isLoading
      progress = page.estimatedProgress
      hasPagesBefore = page.canGoBack
      canGoForward = page.canGoForward
    }
  }

  // MARK: - What the page does

  func pageWillLoad(_ url: URL) {
    lastURL = url
  }

  /// A `403` means that the token is old, for example after a restart of the server. It gets a new
  /// one one time. A second `403` comes from the dev server itself, so it shows.
  func shouldShowAnswer(withStatus status: Int?) -> Bool {
    guard status == 403 else {
      hasRenewedToken = false
      return true
    }
    guard !hasRenewedToken else { return true }
    hasRenewedToken = true
    phase = .opening
    Task { await open() }
    return false
  }

  func pageDidAppear() {
    hasPage = true
    phase = .shown
  }

  /// Without this, a first page that only leads to another site would open forever.
  func pageLeads(to site: String) {
    guard phase == .opening else { return }
    phase = .failed(
      String(localized: "This page leads to \(site). The preview shows only the dev server."))
  }

  func pageCannotLoad(_ reason: LocalizedStringResource) {
    phase = .failed(String(localized: reason))
  }

  func pageDidFail(_ error: any Error) {
    let error = error as NSError
    // A new load took the place of this one, or the delegate stopped it.
    let isCancelled = error.domain == NSURLErrorDomain && error.code == NSURLErrorCancelled
    let isInterrupted = error.domain == "WebKitErrorDomain" && error.code == 102
    guard !isClosed, !isCancelled, !isInterrupted else { return }
    // The description can have the full URL.
    logger.error("Page failed: \(error.domain, privacy: .public) \(error.code, privacy: .public)")
    // The codes mislead: WebKit reports "bad URL" when the proxy cannot reach the Mac.
    phase = .failed(String(localized: "The page did not load, because the Mac did not answer."))
  }

  func pageDidCrash() {
    guard !isClosed else { return }
    logger.error("The web process ended.")
    hasPage = false
    let now = ContinuousClock.now
    defer { lastCrash = now }
    if let lastCrash, now - lastCrash < Self.crashPause {
      phase = .failed(String(localized: "The page stopped two times in a row."))
      return
    }
    page?.reload()
  }

  // MARK: - Close

  func close() {
    guard !isClosed else { return }
    isClosed = true
    dialogs.close()
    observations.removeAll()
    page?.stopLoading()
    page?.navigationDelegate = nil
    page?.uiDelegate = nil
    page?.removeFromSuperview()
    delegate = nil
    page = nil
    store = nil
  }

  // MARK: - Helpers

  private struct BadAnswer: LocalizedError {
    var errorDescription: String? {
      String(localized: "The server gave an address that does not work.")
    }
  }

  private static func describe(_ error: any Error) -> String {
    if case RequestFailure.server(let refusal) = error, refusal.code == .unknownPreview {
      return String(localized: "The dev server does not run any more.")
    }
    return error.localizedDescription
  }
}
