import UIKit

/// A question or a message of a preview. It gets its answer exactly one time, because WebKit stops
/// the app when a page never gets an answer or gets two.
@MainActor
final class PreviewDialog {
  enum Kind: Equatable {
    case alert
    case confirm
    case prompt(defaultText: String)
    case safari
  }

  enum Answer {
    case cancel
    /// The text is that of a `prompt`.
    case accept(text: String)
  }

  let kind: Kind
  fileprivate let title: String
  fileprivate let message: String?
  private var onAnswer: ((Answer) -> Void)?

  init(_ kind: Kind, title: String, message: String?, onAnswer: @escaping (Answer) -> Void) {
    self.kind = kind
    self.title = title
    self.message = message
    self.onAnswer = onAnswer
  }

  fileprivate func finish(_ answer: Answer) {
    let onAnswer = onAnswer
    self.onAnswer = nil
    onAnswer?(answer)
  }
}

/// Shows the dialogs of a preview one after the other. It uses UIKit, because SwiftUI can lose an
/// alert that comes directly after another one, and a page often shows two in a row.
@MainActor
final class PreviewDialogs {
  /// Shows the alerts.
  weak var presenter: UIViewController?

  private var waiting: [PreviewDialog] = []
  private var shown: PreviewDialog?
  private var isClosed = false
  private var showTask: Task<Void, Never>?

  private static let retryDelay: Duration = .milliseconds(100)

  func contains(_ kind: PreviewDialog.Kind) -> Bool {
    shown?.kind == kind || waiting.contains { $0.kind == kind }
  }

  func show(_ dialog: PreviewDialog) {
    guard !isClosed else {
      dialog.finish(.cancel)
      return
    }
    waiting.append(dialog)
    if showTask == nil { showTask = Task { await showWaiting() } }
  }

  /// Answers all dialogs with "Cancel".
  func close() {
    isClosed = true
    showTask?.cancel()
    let open = [shown].compactMap(\.self) + waiting
    shown = nil
    waiting.removeAll()
    for dialog in open { dialog.finish(.cancel) }
  }

  private func showWaiting() async {
    while !isClosed, !waiting.isEmpty {
      // The earlier alert, or for example the file picker of the page, can still be there.
      if let presenter, presenter.viewIfLoaded?.window != nil,
        presenter.presentedViewController == nil
      {
        let dialog = waiting.removeFirst()
        shown = dialog
        presenter.present(makeAlert(for: dialog), animated: true)
      } else {
        try? await Task.sleep(for: Self.retryDelay)
      }
    }
    showTask = nil
  }

  private func makeAlert(for dialog: PreviewDialog) -> UIAlertController {
    let alert = UIAlertController(
      title: dialog.title, message: dialog.message, preferredStyle: .alert)
    if case .prompt(let defaultText) = dialog.kind {
      alert.addTextField { $0.text = defaultText }
    }
    if dialog.kind != .alert {
      alert.addAction(
        UIAlertAction(title: String(localized: "Cancel"), style: .cancel) { [weak self] _ in
          self?.finish(dialog, .cancel)
        })
    }
    let acceptTitle =
      dialog.kind == .safari ? String(localized: "Open in Safari") : String(localized: "OK")
    alert.addAction(
      UIAlertAction(title: acceptTitle, style: .default) { [weak self, weak alert] _ in
        self?.finish(dialog, .accept(text: alert?.textFields?.first?.text ?? ""))
      })
    return alert
  }

  private func finish(_ dialog: PreviewDialog, _ answer: PreviewDialog.Answer) {
    if shown === dialog { shown = nil }
    dialog.finish(answer)
  }
}
