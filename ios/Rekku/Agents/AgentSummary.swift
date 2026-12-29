import RekkuProtocol
import SwiftUI

/// How many agents and automations need the owner and how many agents are done. A tap opens the
/// next one of them.
struct AgentSummary: View {
  let projects: [AgentProject]
  let automations: [AutomationRun]
  let current: AgentID?
  let onOpen: (AgentID) -> Void
  let onOpenAutomation: (AutomationRun) -> Void

  private enum UrgentID: Equatable {
    case automation(String)
    case agent(AgentID)
  }

  /// The agent or automation that the last tap opened. On iPhone no chat is selected while the list
  /// shows.
  @State private var lastOpenedDone: AgentID?
  @State private var lastOpenedUrgent: UrgentID?

  var body: some View {
    let agents = projects.agents
    let urgentAutomations = automations.filter { $0.kind.isUrgent }
    let waitingCount = agents.count { $0.status == .waiting } + urgentAutomations.count
    let doneCount = agents.count { $0.status == .done }
    if waitingCount + doneCount > 0 {
      HStack(spacing: 20) {
        if waitingCount > 0 {
          SummaryButton(
            title: waitingCount.needYouText, symbolName: "circle.fill", symbolScale: 0.6,
            color: Theme.waiting
          ) { openNextUrgent(urgentAutomations: urgentAutomations, agents: agents) }
        }
        if doneCount > 0 {
          SummaryButton(
            title: "\(doneCount) done", symbolName: "checkmark", symbolScale: 0.85,
            color: Theme.done
          ) { openNextDone() }
        }
      }
      .padding(.horizontal, 17)
      .modifier(PlainListRow())
      .selectionDisabled()
      .onChange(of: current) { lastOpenedUrgent = nil }
    }
  }

  private func openNextUrgent(urgentAutomations: [AutomationRun], agents: [Agent]) {
    let targets: [(UrgentID, () -> Void)] =
      urgentAutomations.map { run in
        (.automation(run.id), { onOpenAutomation(run) })
      }
      + agents.filter { $0.status == .waiting }.map { agent in
        (.agent(agent.agent), { onOpen(agent.agent) })
      }
    guard !targets.isEmpty else { return }
    // Opening a chat-less automation sheet leaves `current` unchanged, so keep cycling from it
    // until the user selects another chat.
    let isLastChatlessAutomation: Bool =
      if case .automation(let id) = lastOpenedUrgent {
        urgentAutomations.first { $0.id == id }?.chat == nil
      } else {
        false
      }
    let currentTarget: UrgentID? =
      isLastChatlessAutomation
      ? nil
      : current.flatMap { id in
        let candidate =
          urgentAutomations.first(where: { $0.chat?.agent == id }).map {
            UrgentID.automation($0.id)
          } ?? .agent(id)
        return targets.first { $0.0 == candidate }?.0
      }
    let anchor = currentTarget ?? lastOpenedUrgent
    let start = targets.firstIndex { $0.0 == anchor }.map { ($0 + 1) % targets.count } ?? 0
    let (id, action) = targets[start]
    lastOpenedUrgent = id
    action()
  }

  private func openNextDone() {
    guard let next = projects.next(.done, after: current ?? lastOpenedDone) else { return }
    lastOpenedDone = next
    onOpen(next)
  }
}

private struct SummaryButton: View {
  let title: String
  let symbolName: String
  let symbolScale: CGFloat
  let color: Color
  let action: () -> Void

  @ScaledMetric(relativeTo: .subheadline) private var symbolSize = 14.0

  var body: some View {
    Button(action: action) {
      HStack(spacing: 5) {
        Image(systemName: symbolName)
          .font(.system(size: symbolSize * symbolScale, weight: .bold))
        Text(title)
          .monospacedDigit()
          .contentTransition(.numericText())
      }
      .font(.subheadline)
      .foregroundStyle(color)
      .frame(minHeight: 44)
      .contentShape(.rect)
    }
    // A list row runs all of its plain buttons with one tap. A borderless button runs alone.
    .buttonStyle(.borderless)
    .accessibilityHint("Opens the next one")
  }
}

extension Int {
  /// For example "2 need you".
  var needYouText: String {
    self == 1 ? "1 needs you" : "\(self) need you"
  }
}
