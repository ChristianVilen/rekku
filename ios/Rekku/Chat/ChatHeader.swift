import RekkuProtocol
import SwiftUI

/// The title of a chat in the navigation bar: the chat title, and below it the status, the
/// program, and the place of the agent. A tap opens the settings of the agent.
struct ChatHeader: View {
  let agent: Agent
  /// `true` while the agent runs everything without asking, or will do so.
  let isBypassing: Bool
  let onOpenSettings: () -> Void

  var body: some View {
    Button(action: onOpenSettings) {
      VStack(alignment: .leading, spacing: 2) {
        HStack(spacing: 5) {
          Text(agent.chatTitle)
            .font(.headline)
            .foregroundStyle(Theme.strong)
          Image(systemName: "chevron.down")
            .font(.caption2.weight(.bold))
            .foregroundStyle(Theme.muted)
            .accessibilityHidden(true)
        }
        .lineLimit(1)
        HStack(spacing: 6) {
          if isBypassing { BypassMark() }
          // On a narrow screen the model goes away first, then the project. The status always stays.
          ViewThatFits(in: .horizontal) {
            HeaderDetails(agent: agent, model: agent.model, place: fullPlace)
              .fixedSize()
            HeaderDetails(agent: agent, model: nil, place: fullPlace)
              .fixedSize()
            HeaderDetails(agent: agent, model: nil, place: agent.branchTitle)
          }
        }
      }
      .frame(maxWidth: .infinity, alignment: .leading)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    // A navigation bar does not grow with the text.
    .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(.isHeader)
    .accessibilityHint("Opens the model, the effort, and the mode")
  }

  private var fullPlace: String {
    agent.project == agent.branchTitle
      ? agent.project : "\(agent.project) › \(agent.branchTitle)"
  }
}

private struct BypassMark: View {
  var body: some View {
    Text("Bypass")
      .font(.caption2.weight(.bold))
      .foregroundStyle(Theme.onAccent)
      .padding(.horizontal, 6)
      .padding(.vertical, 1)
      .background(Theme.failure, in: .capsule)
      .fixedSize()
      .accessibilityLabel("Bypass permissions")
  }
}

private struct HeaderDetails: View {
  let agent: Agent
  let model: String?
  let place: String

  var body: some View {
    HStack(spacing: 6) {
      HStack(spacing: 5) {
        StatusMark(status: agent.status, reason: agent.reason, size: 11)
          .accessibilityHidden(true)
        statusText
          .foregroundStyle(agent.status == .waiting ? Theme.waiting : Theme.muted)
      }
      .fixedSize()
      .layoutPriority(1)
      AgentKindMark(kind: agent.kind, size: 11)
      Text(verbatim: [model, place].compactMap(\.self).joined(separator: " · "))
        .foregroundStyle(Theme.muted)
        .truncationMode(.middle)
    }
    .font(.caption)
    .lineLimit(1)
  }

  private var statusText: Text {
    agent.reasonText.map { Text($0) } ?? agent.status.label
  }
}
