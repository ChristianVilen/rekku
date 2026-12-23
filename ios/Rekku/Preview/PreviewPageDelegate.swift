import Foundation
import WebKit

/// Decides what the page of a preview can load and shows its dialogs.
@MainActor
final class PreviewPageDelegate: NSObject, WKNavigationDelegate, WKUIDelegate {
  private let origin: PreviewOrigin
  private let address: String
  private let dialogs: PreviewDialogs
  private weak var model: PreviewModel?
  /// When the owner answered the last question about another site.
  private var lastSafariAnswer: ContinuousClock.Instant?

  /// After an answer, a page that keeps asking must leave time for a tap on **Close**.
  private static let safariPause: Duration = .seconds(3)

  init(origin: PreviewOrigin, address: String, dialogs: PreviewDialogs, model: PreviewModel) {
    self.origin = origin
    self.address = address
    self.dialogs = dialogs
    self.model = model
  }

  // MARK: - Navigation

  func webView(_ page: WKWebView, decidePolicyFor action: WKNavigationAction) async
    -> WKNavigationActionPolicy
  {
    // A frame of another site can name the main frame as its target, so ask for the target.
    let isSubframe = action.targetFrame.map { !$0.isMainFrame } ?? false
    let url = action.request.url
    switch PreviewNavigation(to: url, isSubframe: isSubframe, origin: origin) {
    case .load:
      guard !action.shouldPerformDownload else { return .cancel }
      if action.targetFrame?.isMainFrame == true, let url { model?.pageWillLoad(url) }
      return .allow
    case .offerSafari:
      offerSafari(for: action, on: page)
      return .cancel
    case .ignore:
      return .cancel
    }
  }

  func webView(_ page: WKWebView, decidePolicyFor response: WKNavigationResponse) async
    -> WKNavigationResponsePolicy
  {
    guard response.isForMainFrame, let model else { return .allow }
    let status = (response.response as? HTTPURLResponse)?.statusCode
    guard model.shouldShowAnswer(withStatus: status) else { return .cancel }
    guard response.canShowMIMEType else {
      model.pageCannotLoad("Rekku cannot show this kind of file.")
      return .cancel
    }
    return .allow
  }

  func webView(_ page: WKWebView, didCommit navigation: WKNavigation!) {
    model?.pageDidAppear()
  }

  func webView(
    _ page: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!,
    withError error: any Error
  ) {
    model?.pageDidFail(error)
  }

  func webView(_ page: WKWebView, didFail navigation: WKNavigation!, withError error: any Error) {
    model?.pageDidFail(error)
  }

  func webViewWebContentProcessDidTerminate(_ page: WKWebView) {
    model?.pageDidCrash()
  }

  // MARK: - New windows and other sites

  func webView(
    _ page: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
    for action: WKNavigationAction, windowFeatures: WKWindowFeatures
  ) -> WKWebView? {
    switch PreviewNavigation(to: action.request.url, isSubframe: false, origin: origin) {
    case .load:
      // An empty window has nothing to show in place of the page.
      if let url = action.request.url, PreviewOrigin(url) == origin { page.load(action.request) }
    case .offerSafari: offerSafari(for: action, on: page)
    case .ignore: break
    }
    return nil
  }

  private func offerSafari(for action: WKNavigationAction, on page: WKWebView) {
    guard let url = action.request.url, let host = url.host() else { return }
    let site = url.port.map { "\(host):\($0)" } ?? host
    if action.targetFrame?.isMainFrame == true { model?.pageLeads(to: site) }
    guard !dialogs.contains(.safari) else { return }
    if action.navigationType != .linkActivated, let lastSafariAnswer,
      ContinuousClock.now - lastSafariAnswer < Self.safariPause
    {
      return
    }
    dialogs.show(
      PreviewDialog(
        .safari, title: String(localized: "Open \(site) in Safari?"), message: nil
      ) { [weak self, weak page] answer in
        self?.lastSafariAnswer = .now
        guard case .accept = answer else { return }
        page?.window?.windowScene?.open(url, options: nil)
      })
  }

  // MARK: - Dialogs of the page

  func webView(
    _ page: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
    initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping @MainActor @Sendable () -> Void
  ) {
    dialogs.show(
      PreviewDialog(.alert, title: title(of: frame), message: message) { _ in
        completionHandler()
      })
  }

  func webView(
    _ page: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
    initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping @MainActor @Sendable (Bool) -> Void
  ) {
    dialogs.show(
      PreviewDialog(.confirm, title: title(of: frame), message: message) { answer in
        if case .accept = answer { completionHandler(true) } else { completionHandler(false) }
      })
  }

  func webView(
    _ page: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String,
    defaultText: String?, initiatedByFrame frame: WKFrameInfo,
    completionHandler: @escaping @MainActor @Sendable (String?) -> Void
  ) {
    dialogs.show(
      PreviewDialog(
        .prompt(defaultText: defaultText ?? ""), title: title(of: frame), message: prompt
      ) { answer in
        if case .accept(let text) = answer {
          completionHandler(text)
        } else {
          completionHandler(nil)
        }
      })
  }

  /// Who speaks: the dev server, or the other site in a frame.
  private func title(of frame: WKFrameInfo) -> String {
    let speaker = frame.securityOrigin
    let isDevServer = speaker.host.isEmpty || speaker.host == origin.host
    return isDevServer ? address : speaker.host
  }
}
