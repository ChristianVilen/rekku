import RekkuProtocol
import SwiftUI

/// A tool call, reasoning, a subagent, or a notice: one line. A tap shows the start of its
/// content, and "Show all" shows the rest on its own screen.
struct ActivityRow: View {
  let model: ChatItemModel
  let onToggle: () -> Void
  /// `nil` when the server has no more than the text of the item.
  let onLoadDetail: (() -> Void)?
  let onOpenImage: (ChatImage) -> Void

  @ScaledMetric(relativeTo: .subheadline) private var iconWidth = 24.0
  @State private var isOpen = false

  var body: some View {
    let item = model.item
    let loadsDetail = onLoadDetail != nil && (item.detail || item.cut)
    // The server sends the text of the reasoning in `text`, without `detail`.
    let canOpen = loadsDetail || (item.kind == .reasoning && !item.text.isEmpty)
    VStack(alignment: .leading, spacing: 8) {
      if canOpen {
        Button {
          onToggle()
          isOpen.toggle()
        } label: {
          HStack(spacing: 8) {
            ActivityLine(kind: item.kind, state: item.state, text: item.lineText)
            Image(systemName: "chevron.right")
              .font(.caption.weight(.semibold))
              .foregroundStyle(Theme.faint)
              .rotationEffect(.degrees(isOpen ? 90 : 0))
          }
          .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityHint(isOpen ? "Hides the content" : "Shows the content")
      } else {
        ActivityLine(kind: item.kind, state: item.state, text: item.lineText)
      }
      if let images = item.images, !images.isEmpty {
        PromptImages(images: images, onOpen: onOpenImage)
          .padding(.leading, iconWidth + 8)
      }
      if isOpen, canOpen {
        if loadsDetail, let onLoadDetail {
          ActivityDetail(model: model, detail: model.detail, onLoadDetail: onLoadDetail)
            // The model forgets the content when the item changes.
            .onChange(of: model.detail == nil, initial: true) { _, isMissing in
              if isMissing { onLoadDetail() }
            }
        } else {
          ActivityDetail(
            model: model,
            detail: .loaded(
              sections: [DetailSection(format: .markdown, text: item.text)], isCut: false),
            onLoadDetail: {})
        }
      }
    }
  }
}

extension ChatItem {
  fileprivate var lineText: String {
    guard kind == .reasoning else { return text }
    return state == .running ? String(localized: "Thinking") : String(localized: "Reasoning")
  }
}

private struct ActivityLine: View {
  let kind: ItemKind
  let state: ItemState
  let text: String

  @ScaledMetric(relativeTo: .subheadline) private var iconWidth = 24.0

  var body: some View {
    HStack(alignment: .firstTextBaseline, spacing: 8) {
      icon
        .frame(width: iconWidth)
      Text(verbatim: text)
        .lineLimit(kind == .notice ? nil : 2)
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
    .font(.subheadline)
    .foregroundStyle(Theme.muted)
    .frame(minHeight: 30)
    .accessibilityElement(children: .combine)
  }

  @ViewBuilder
  private var icon: some View {
    switch state {
    case .running:
      WorkingRing()
        .frame(width: iconWidth * 0.55, height: iconWidth * 0.55)
        // A shape has no text baseline. This puts its middle at the middle of the letters.
        .alignmentGuide(.firstTextBaseline) { $0[VerticalAlignment.center] + 5 }
        .accessibilityElement()
        .accessibilityLabel("Running")
    case .failed:
      Image(systemName: "xmark.circle.fill")
        .foregroundStyle(Theme.failure)
        .accessibilityLabel("Failed")
    case .interrupted:
      Image(systemName: "stop.circle")
        .accessibilityLabel("Interrupted")
    case .complete, .unknown:
      Image(systemName: ActivitySymbol.name(kind: kind, text: text))
        .accessibilityHidden(true)
    }
  }
}

/// The symbol for an activity. The protocol gives a tool call only its line, so this looks at the
/// first words. Keep them in sync with `summary` in `server/internal/chasm/tools.go`. The first
/// match counts.
enum ActivitySymbol {
  private static let toolSymbols: [(starts: [String], symbol: String)] = [
    (["Searched the web", "Searching the web", "Fetched", "Fetching"], "globe"),
    (["Searched", "Searching"], "magnifyingglass"),
    (["Read ", "Reading "], "doc.text"),
    (["Edited", "Editing", "Tried to edit"], "pencil"),
    (["Wrote", "Writing", "Tried to write"], "square.and.pencil"),
    (["Ran ", "Running "], "terminal"),
    (["Used the skill", "Using the skill"], "sparkles"),
    (["Asked a question", "Asking a question"], "questionmark.bubble"),
    (["Proposed a plan", "Proposing a plan"], "list.clipboard"),
    (["Managed", "Managing"], "person.2"),
    (["Called", "Calling"], "puzzlepiece.extension"),
  ]

  static func name(kind: ItemKind, text: String) -> String {
    switch kind {
    case .tool:
      toolSymbols.first { $0.starts.contains(where: text.hasPrefix) }?.symbol
        ?? "wrench.and.screwdriver"
    case .reasoning: "brain"
    case .subagent: "person.2"
    default: "info.circle"
    }
  }
}

/// The start of the content of an opened activity.
private struct ActivityDetail: View {
  let model: ChatItemModel
  let detail: ChatItemModel.Detail?
  let onLoadDetail: () -> Void

  @State private var showsAll = false

  var body: some View {
    switch detail {
    case .loading, nil:
      ProgressView()
        .frame(maxWidth: .infinity)
    case .failed(let message):
      HStack {
        Text(message)
          .foregroundStyle(Theme.muted)
        Spacer()
        Button("Try again", action: onLoadDetail)
          .buttonStyle(CardTextButtonStyle())
      }
      .font(.footnote)
    case .loaded(let sections, let isCut):
      let preview = sections.preview()
      VStack(alignment: .leading, spacing: 4) {
        DetailSectionsView(sections: preview.sections)
        if preview.isShort {
          ShowAllButton { showsAll = true }
        } else if isCut {
          CutNotice()
        }
      }
      .sheet(isPresented: $showsAll) {
        DetailScreen(
          title: model.item.kind == .reasoning ? String(localized: "Reasoning") : model.item.text,
          detail: detail,
          images: model.item.images ?? [])
      }
    }
  }
}
