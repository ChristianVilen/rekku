import RekkuProtocol
import SwiftUI

/// One agent of the group **Snoozed**: its title, its project, and when it wakes.
struct SnoozedAgentRow: View {
  let agent: Agent
  let isSelected: Bool
  let actions: AgentListActions
  let onOpen: (AgentID) -> Void
  let onOpenSecondary: ((AgentID) -> Void)?

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    // At accessibility text sizes the text goes under the marks, as in `AgentRow`.
    let layout =
      dynamicTypeSize.isAccessibilitySize
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6))
      : AnyLayout(HStackLayout(spacing: 9))
    Button {
      onOpen(agent.agent)
    } label: {
      layout {
        HStack(spacing: 9) {
          StatusMark(status: agent.status, reason: agent.reason)
          AgentKindMark(kind: agent.kind)
        }
        VStack(alignment: .leading, spacing: 1) {
          Text(agent.chatTitle)
            .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)
          Text(verbatim: "\(agent.project) · \(agent.snoozeText)")
            .font(.footnote)
            .foregroundStyle(isSelected ? Theme.soft : Theme.faint)
          AgentUnsentLine(agent: agent, isSelected: isSelected)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
      }
      .accessibilityElement(children: .combine)
      .padding(.vertical, 4)
      .frame(maxWidth: .infinity, minHeight: 44)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
    .modifier(AgentTreeRow(part: .middle, isFramed: false, isSelected: isSelected))
    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
      Button("Wake", systemImage: "sun.max.fill") { actions.wake(agent) }
        .tint(Theme.snoozeAction)
        .disabled(!actions.canAct)
    }
    .contextMenu {
      AgentMenu(agent: agent, actions: actions, onOpenSecondary: onOpenSecondary)
    }
  }
}
