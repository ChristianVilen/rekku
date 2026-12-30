import RekkuProtocol
import SwiftUI

/// One chat in the search of the agent list.
struct FoundChatRow: View {
  let row: ChatSearchList.Row
  let query: String
  /// `true` for the open chat on iPad.
  let isSelected: Bool

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let isLarge = dynamicTypeSize.isAccessibilitySize
    VStack(alignment: .leading, spacing: 3) {
      if isLarge {
        HStack(spacing: 10) {
          marks
          Spacer()
          age
        }
        title(lineLimit: 3)
      } else {
        HStack(spacing: 9) {
          marks
          title(lineLimit: 1)
            .frame(maxWidth: .infinity, alignment: .leading)
          age
        }
      }
      FoundChatPlace(
        place: place, profile: profile, stateLabel: stateLabel, isSelected: isSelected)
      if let snippet = row.result?.snippet, !snippet.text.isEmpty {
        SnippetText(snippet: snippet, isSelected: isSelected)
          .lineLimit(isLarge ? 5 : 2)
      }
    }
    .multilineTextAlignment(.leading)
    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
    .accessibilityElement(children: .combine)
  }

  @ViewBuilder private var marks: some View {
    switch row {
    case .agent(let agent, _):
      StatusMark(status: agent.status, reason: agent.reason)
      AgentKindMark(kind: agent.kind)
    case .chat(let result):
      PastChatMark(state: result.state)
      AgentKindMark(kind: result.kind)
    }
  }

  private func title(lineLimit: Int) -> some View {
    titleText
      .foregroundStyle(Theme.text)
      .lineLimit(lineLimit)
  }

  private var titleText: Text {
    switch row {
    case .agent(let agent, _):
      let title = agent.chatTitle
      return Text(title, matches: SearchWords(query).matches(in: title))
    case .chat(let result):
      return result.title.isEmpty
        ? Text(result.shownTitle) : Text(result.title, matches: result.titleMatches)
    }
  }

  @ViewBuilder private var age: some View {
    if let date {
      AgeText(since: date)
        .foregroundStyle(isSelected ? Theme.soft : Theme.faint)
    }
  }

  private var date: Date? {
    switch row {
    case .agent(let agent, let found): found?.atDate ?? agent.sinceDate
    case .chat(let result): result.atDate
    }
  }

  private var place: String? {
    switch row {
    case .agent(let agent, _): "\(agent.project) › \(agent.branchTitle)"
    case .chat(let result): result.place
    }
  }

  private var profile: Profile? {
    switch row {
    case .agent(let agent, let found): agent.profile ?? found?.profile
    case .chat(let result): result.profile
    }
  }

  private var stateLabel: String? {
    switch row {
    case .agent: nil
    case .chat(let result): result.state.label
    }
  }
}

/// The place, the profile, and where the chat is now. On more than one line when they do not fit.
private struct FoundChatPlace: View {
  let place: String?
  let profile: Profile?
  let stateLabel: String?
  let isSelected: Bool

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let layout =
      dynamicTypeSize.isAccessibilitySize
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 3))
      : AnyLayout(HStackLayout(spacing: 6))
    layout {
      if let place, !place.isEmpty {
        Text(verbatim: place)
          .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
          .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)
          .truncationMode(.middle)
      }
      if let profile { ProfileBadge(profile: profile) }
      if let stateLabel {
        Text(stateLabel)
          .foregroundStyle(isSelected ? Theme.soft : Theme.faint)
          .fixedSize()
      }
    }
    .font(.footnote)
  }
}

private struct SnippetText: View {
  let snippet: SearchSnippet
  let isSelected: Bool

  var body: some View {
    let text = Text(snippet.text, matches: snippet.matches)
    Group {
      if snippet.by == .prompt {
        Text("\(Text("You:").fontWeight(.semibold)) \(text)")
      } else {
        text
      }
    }
    .font(.subheadline)
    .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
  }
}

/// A chat that is not in the agent list has no status, so it has the symbol of its place.
private struct PastChatMark: View {
  let state: PastChatState

  @ScaledMetric(relativeTo: .body) private var size = 17.0

  var body: some View {
    Image(systemName: symbolName)
      .resizable()
      .scaledToFit()
      .foregroundStyle(Theme.faint)
      .frame(width: size, height: size)
      .accessibilityHidden(true)
  }

  private var symbolName: String {
    switch state {
    case .open: "bubble.left"
    case .archived: "archivebox"
    case .past, .unknown: "clock.arrow.circlepath"
    }
  }
}

extension PastChatState {
  /// `nil` for an open chat.
  fileprivate var label: String? {
    switch self {
    case .open: nil
    case .archived: String(localized: "Archived")
    case .past, .unknown: String(localized: "Only in the history")
    }
  }
}

extension SearchResult {
  var shownTitle: String {
    title.isEmpty ? String(localized: "Chat without a title") : title
  }
}

extension ChatSearchList.Row {
  var result: SearchResult? {
    switch self {
    case .agent(_, let found): found
    case .chat(let result): result
    }
  }
}

extension Text {
  /// A text of the server on one line, with its found words marked. The weight also shows them
  /// without colour.
  fileprivate init(_ text: String, matches: [TextMatch]?) {
    var marked = AttributedString()
    for part in MatchedText.parts(of: text, matches: matches) {
      var piece = AttributedString(part.text.map { $0.isNewline ? " " : String($0) }.joined())
      if part.isMatch {
        piece.foregroundColor = Theme.accent
        piece.inlinePresentationIntent = .stronglyEmphasized
      }
      marked += piece
    }
    self.init(marked)
  }
}
