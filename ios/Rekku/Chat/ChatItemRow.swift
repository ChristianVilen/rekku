import RekkuProtocol
import SwiftUI

/// One item of a chat.
struct ChatItemRow: View {
  let model: ChatItemModel
  let onToggle: () -> Void
  /// `nil` in a past chat, where the server has no more than the text of an item.
  let onLoadDetail: (() -> Void)?
  let onOpenImage: (ChatImage) -> Void

  var body: some View {
    let item = model.item
    switch item.kind {
    case .prompt:
      PromptRow(
        text: item.text, images: item.images ?? [], from: item.from, onOpenImage: onOpenImage
      ) { fullTextButton(item) }
    case .reply:
      VStack(alignment: .leading, spacing: 8) {
        MarkdownText(text: item.text)
        ReplyStateNote(state: item.state)
        fullTextButton(item)
      }
    case .plan:
      DocumentRow(title: "Plan", symbolName: "list.clipboard", text: item.text) {
        fullTextButton(item)
      }
    case .todos:
      DocumentRow(title: "Tasks", symbolName: "checklist", text: item.text) {
        fullTextButton(item)
      }
    case .reasoning, .tool, .subagent, .notice, .unknown:
      ActivityRow(
        model: model, onToggle: onToggle, onLoadDetail: onLoadDetail, onOpenImage: onOpenImage)
    }
  }

  @ViewBuilder
  private func fullTextButton(_ item: ChatItem) -> some View {
    if let onLoadDetail {
      if item.cut || item.detail {
        FullTextButton(model: model, onLoadDetail: onLoadDetail)
      }
    } else if item.cut {
      CutNotice()
    }
  }
}

private struct PromptRow<Footer: View>: View {
  /// It can be empty when the prompt has images.
  let text: String
  let images: [ChatImage]
  /// Who sent the prompt, when it was not the owner.
  let from: String?
  let onOpenImage: (ChatImage) -> Void
  @ViewBuilder let footer: Footer

  var body: some View {
    VStack(alignment: .trailing, spacing: 4) {
      if let from {
        Label(from, systemImage: "arrow.turn.down.right")
          .font(.caption.weight(.semibold))
          .foregroundStyle(Theme.muted)
      }
      VStack(alignment: .leading, spacing: 8) {
        PromptImages(images: images, onOpen: onOpenImage)
        if !text.isEmpty {
          let isOwn = from == nil
          Text(verbatim: text)
            .textSelection(.enabled)
            .accessibilityLabel(
              Text(verbatim: isOwn ? String(localized: "You: \(text)") : text)
            )
            .accessibilityAddTraits(isOwn ? .isHeader : [])
        }
        footer
      }
      .padding(.horizontal, 14)
      .padding(.vertical, 10)
      .background {
        // With a text, that is the heading.
        if from == nil, text.isEmpty {
          Color.clear
            .accessibilityElement()
            .accessibilityLabel("You")
            .accessibilityAddTraits(.isHeader)
            .accessibilitySortPriority(1)
        }
      }
      .background(Theme.raised, in: .rect(cornerRadius: 14))
    }
    .padding(.leading, 48)
    .frame(maxWidth: .infinity, alignment: .trailing)
  }
}

/// A plan or a task list: a text with its own place in the chat.
private struct DocumentRow<Footer: View>: View {
  let title: LocalizedStringKey
  let symbolName: String
  let text: String
  @ViewBuilder let footer: Footer

  var body: some View {
    VStack(alignment: .leading, spacing: 10) {
      Label(title, systemImage: symbolName)
        .font(.subheadline.weight(.semibold))
        .foregroundStyle(Theme.muted)
        .accessibilityAddTraits(.isHeader)
      MarkdownText(text: text)
      footer
    }
    .padding(14)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
    .overlay {
      RoundedRectangle(cornerRadius: 12)
        .strokeBorder(Theme.border, lineWidth: 1)
        .allowsHitTesting(false)
    }
  }
}

/// Says that a reply is not complete.
private struct ReplyStateNote: View {
  let state: ItemState

  var body: some View {
    switch state {
    case .failed:
      Label("The reply failed", systemImage: "xmark.circle")
        .font(.footnote)
        .foregroundStyle(Theme.failure)
    case .interrupted:
      Label("Interrupted", systemImage: "stop.circle")
        .font(.footnote)
        .foregroundStyle(Theme.muted)
    case .running, .complete, .unknown:
      EmptyView()
    }
  }
}

private struct FullTextButton: View {
  let model: ChatItemModel
  let onLoadDetail: () -> Void

  @State private var isPresented = false

  var body: some View {
    ShowAllButton { isPresented = true }
      .sheet(isPresented: $isPresented) {
        ItemDetailScreen(model: model, onLoadDetail: onLoadDetail)
      }
  }
}

/// All content of one item. It loads again when the item changes.
struct ItemDetailScreen: View {
  let model: ChatItemModel
  let onLoadDetail: () -> Void

  var body: some View {
    DetailScreen(
      title: title, detail: model.detail, images: model.item.images ?? [],
      onLoadDetail: onLoadDetail
    )
    .onChange(of: model.detail == nil, initial: true) { _, isMissing in
      if isMissing { onLoadDetail() }
    }
  }

  private var title: String {
    switch model.item.kind {
    case .prompt: String(localized: "Prompt")
    case .reply: String(localized: "Reply")
    case .plan: String(localized: "Plan")
    case .todos: String(localized: "Tasks")
    case .reasoning: String(localized: "Reasoning")
    case .tool, .subagent, .notice, .unknown: model.item.text
    }
  }
}
