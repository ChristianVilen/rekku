#if DEBUG
  import Foundation
  import RekkuProtocol
  import WebKit

  // The invented dev servers of the demo. The demo has no network, so their pages come from
  // `DemoPreviewPages`.
  extension DemoMac {
    /// The preview works.
    static let normalPreview = DevServer(port: 5173, command: "npm run dev")
    /// The preview needs 4 seconds.
    static let slowPreview = DevServer(
      port: 6006, command: "storybook dev --port 6006 --no-open --config-dir tools/storybook")
    /// The preview ended a moment ago: the answer is `unknown_preview`.
    static let endedPreview = DevServer(port: 4000)
    /// Each load fails.
    static let brokenPreview = DevServer(port: 9000, command: "python3 -m http.server 9000")

    static let previews: [AgentID: [DevServer]] = [
      longChatAgent: [normalPreview],
      questionAgent: [endedPreview, normalPreview, slowPreview, brokenPreview],
      snoozedUntilNeededAgent: [normalPreview],
    ]

    func openPreview(_ message: OpenPreview) throws(Refusal) -> PreviewAccess {
      let listed = agents.first { $0.agent == message.agent }?.previews ?? []
      guard listed.contains(where: { $0.port == message.port }),
        message.port != Self.endedPreview.port
      else {
        throw Refusal(
          code: .unknownPreview, message: "The agent has no dev server on port \(message.port).")
      }
      return PreviewAccess(
        re: message.id,
        url: "\(DemoPreviewPages.scheme)://\(PairedHost.demo.host):\(message.port)/",
        token: "demo-preview-token")
    }
  }

  /// Answers the requests of the web view of one preview.
  final class DemoPreviewPages: NSObject, WKURLSchemeHandler {
    static let scheme = "rekku-demo"

    private var stopped: Set<ObjectIdentifier> = []

    func webView(_ page: WKWebView, start task: any WKURLSchemeTask) {
      guard let url = task.request.url else { return }
      if url.port == DemoMac.brokenPreview.port || url.path() == "/broken" {
        task.didFailWithError(URLError(.badURL))
      } else if url.port == DemoMac.slowPreview.port {
        Task {
          try? await Task.sleep(for: .seconds(4))
          if stopped.remove(ObjectIdentifier(task)) == nil { answer(task, url) }
        }
      } else {
        answer(task, url)
      }
    }

    func webView(_ page: WKWebView, stop task: any WKURLSchemeTask) {
      stopped.insert(ObjectIdentifier(task))
    }

    private func answer(_ task: any WKURLSchemeTask, _ url: URL) {
      let html = Data(Self.html(path: url.path()).utf8)
      task.didReceive(
        URLResponse(
          url: url, mimeType: "text/html", expectedContentLength: html.count,
          textEncodingName: "utf-8"))
      task.didReceive(html)
      task.didFinish()
    }

    private static func html(path: String) -> String {
      """
      <!doctype html>
      <meta name="viewport" content="width=device-width, initial-scale=1">
      <title>Demo \(path)</title>
      <style>
        body { font: 17px system-ui; margin: 0; padding: 20px; background: #fffdf5; color: #222 }
        button, a, input { display: block; box-sizing: border-box; width: 100%; margin: 8px 0;
          padding: 11px; font: inherit; text-align: center; border: 1px solid #bbb;
          border-radius: 8px; background: #fff; color: #0a58ca; text-decoration: none }
        #result { min-height: 1.3em; font-weight: 600 }
      </style>
      <h1>Page \(path)</h1>
      <p id="result">Count: 0</p>
      <button onclick="show('Count: ' + ++count)">Count</button>
      <button onclick="alert('Saved.'); show('alert done')">Alert</button>
      <button onclick="show('confirm: ' + confirm('Delete the forecast?'))">Confirm</button>
      <button onclick="show('prompt: ' + prompt('Name of the city?', 'Oulu'))">Prompt</button>
      <button onclick="alert('First'); show('then: ' + confirm('Second'))">Two in a row</button>
      <a href="/second">Same-origin link</a>
      <a href="/window" target="_blank">Same-origin link in a new window</a>
      <button onclick="window.open('/opened')">window.open, same origin</button>
      <a href="https://example.com/page?secret=1">Link to example.com</a>
      <a href="https://example.com/" target="_blank">example.com in a new window</a>
      <button onclick="window.open('https://example.org/')">window.open, example.org</button>
      <button onclick="for (let i = 0; i < 20; i++) setTimeout(
        () => location.href = 'https://example.net/' + i, i * 300)">20 redirects</button>
      <a href="rekku://agents">rekku:// link</a>
      <a href="/broken">Failed load</a>
      <input type="file">
      <input placeholder="Text">
      <script>
        let count = 0
        function show(text) { document.getElementById('result').textContent = text }
      </script>
      """
    }
  }
#endif
