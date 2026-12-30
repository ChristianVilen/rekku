import RekkuProtocol
import SwiftUI

/// Small card at the top of `ChatScreen` that opens an agent whose chat is not on the screen, when
/// that agent starts to wait. When more agents start to wait before the card is gone, it says how
/// many, and opens the first.
struct WaitingAgentToast: View {
  let connection: ServerConnection
  let visibleAgents: Set<AgentID>
  let onJump: (AgentID) -> Void

  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var knownWaitingAgents: Set<AgentID>?
  /// The agents on the card, oldest first.
  @State private var alerts: [Alert] = []

  private struct Alert: Equatable {
    let agent: AgentID
    let project: String
    let title: String
    let reason: AgentReason?
  }

  private var waitingAgents: [Agent]? {
    guard let projects = connection.agentProjects else { return nil }
    var seen: Set<AgentID> = []
    let all = projects.agents + connection.automations.compactMap(\.chat)
    return all.filter { $0.status == .waiting && seen.insert($0.agent).inserted }
  }

  private var spokenText: String {
    guard alerts.count == 1 else { return String(localized: "\(alerts.count) agents wait for you") }
    return String(localized: "\(alerts[0].project) \(alerts[0].title) waits for you")
  }

  var body: some View {
    let waiting = waitingAgents.map { Set($0.map(\.agent)) }
    ZStack {
      if let first = alerts.first {
        Button {
          alerts = []
          onJump(first.agent)
        } label: {
          HStack(spacing: 8) {
            StatusMark(
              status: .waiting, reason: alerts.count == 1 ? first.reason : nil, size: 14)
            Text(verbatim: alerts.count == 1 ? "\(first.project) · \(first.title)" : spokenText)
              .font(.footnote.weight(.semibold))
              .foregroundStyle(Theme.strong)
              .lineLimit(1)
            Text(alerts.count == 1 ? "Open" : "Open the first")
              .font(.footnote.weight(.semibold))
              .foregroundStyle(Theme.accent)
          }
          .padding(.horizontal, 14)
          .frame(minHeight: 44)
          .floatingCard(border: Theme.waiting.opacity(0.55))
          .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .gesture(
          DragGesture(minimumDistance: 12)
            .onEnded { value in
              if value.translation.height < -16 || abs(value.translation.width) > 40 {
                alerts = []
              }
            }
        )
        .padding(.horizontal, 16)
        .padding(.top, 6)
        .transition(
          reduceMotion
            ? .opacity
            : .opacity
              .combined(with: .move(edge: .top))
              .combined(with: .scale(scale: 0.94, anchor: .top))
        )
        .accessibilityLabel(Text(verbatim: spokenText))
        .accessibilityHint(
          alerts.count == 1
            ? "Opens the chat" : "Opens the chat of \(first.project) \(first.title)")
      }
    }
    .animation(.spring(duration: 0.28, bounce: 0.08), value: alerts)
    .onChange(of: waiting, initial: true) { _, nextIDs in
      guard let nextIDs else {
        knownWaitingAgents = nil
        alerts = []
        return
      }
      guard let known = knownWaitingAgents else {
        knownWaitingAgents = nextIDs
        return
      }
      alerts.removeAll { !nextIDs.contains($0.agent) }
      let newlyWaiting = nextIDs.subtracting(known).subtracting(visibleAgents)
      knownWaitingAgents = nextIDs
      let added = (waitingAgents ?? []).filter { newlyWaiting.contains($0.agent) }
      guard !added.isEmpty else { return }
      alerts += added.map {
        Alert(agent: $0.agent, project: $0.project, title: $0.chatTitle, reason: $0.reason)
      }
      AgentHaptics.shared.playWaitingAttention()
      AccessibilityNotification.Announcement(spokenText).post()
    }
    .onChange(of: visibleAgents) { _, visible in
      alerts.removeAll { visible.contains($0.agent) }
    }
    .task(id: alerts.map(\.agent)) {
      guard !alerts.isEmpty else { return }
      try? await Task.sleep(for: .seconds(7))
      if !Task.isCancelled { alerts = [] }
    }
  }
}
