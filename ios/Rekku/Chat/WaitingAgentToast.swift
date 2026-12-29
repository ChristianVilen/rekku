import RekkuProtocol
import SwiftUI

/// Small card at the top of `ChatScreen` that opens an agent whose chat is not on the screen, when
/// that agent starts to wait.
struct WaitingAgentToast: View {
  let connection: ServerConnection
  let visibleAgents: Set<AgentID>
  let onJump: (AgentID) -> Void

  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var knownWaitingAgents: Set<AgentID>?
  @State private var activeAlert: Alert?
  @State private var alertSequence = 0

  private struct Alert: Equatable, Identifiable {
    let agent: AgentID
    let project: String
    let title: String
    let reason: AgentReason?
    let id: Int
  }

  private var waitingAgents: [Agent]? {
    guard let projects = connection.agentProjects else { return nil }
    var seen: Set<AgentID> = []
    let all = projects.agents + connection.automations.compactMap(\.chat)
    return all.filter { $0.status == .waiting && seen.insert($0.agent).inserted }
  }

  var body: some View {
    let waiting = waitingAgents.map { Set($0.map(\.agent)) }
    ZStack {
      if let activeAlert {
        Button {
          self.activeAlert = nil
          onJump(activeAlert.agent)
        } label: {
          HStack(spacing: 8) {
            StatusMark(status: .waiting, reason: activeAlert.reason, size: 14)
            Text(verbatim: "\(activeAlert.project) · \(activeAlert.title)")
              .font(.footnote.weight(.semibold))
              .foregroundStyle(Theme.strong)
              .lineLimit(1)
            Text("Open")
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
                self.activeAlert = nil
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
        .accessibilityLabel(
          Text("\(activeAlert.project) \(activeAlert.title) waits for you. Open the chat."))
      }
    }
    .animation(.spring(duration: 0.28, bounce: 0.08), value: activeAlert)
    .onChange(of: waiting, initial: true) { _, nextIDs in
      guard let nextIDs else {
        knownWaitingAgents = nil
        activeAlert = nil
        return
      }
      guard let known = knownWaitingAgents else {
        knownWaitingAgents = nextIDs
        return
      }
      if let activeAlert, !nextIDs.contains(activeAlert.agent) {
        self.activeAlert = nil
      }
      let newlyWaiting = nextIDs.subtracting(known).subtracting(visibleAgents)
      knownWaitingAgents = nextIDs
      if let candidate = waitingAgents?.first(where: { newlyWaiting.contains($0.agent) }) {
        alertSequence += 1
        activeAlert = Alert(
          agent: candidate.agent,
          project: candidate.project,
          title: candidate.chatTitle,
          reason: candidate.reason,
          id: alertSequence
        )
        AgentHaptics.shared.playWaitingAttention()
      }
    }
    .onChange(of: visibleAgents) { _, visible in
      if let activeAlert, visible.contains(activeAlert.agent) {
        self.activeAlert = nil
      }
    }
    .task(id: activeAlert?.id) {
      guard let currentID = activeAlert?.id else { return }
      try? await Task.sleep(for: .seconds(7))
      guard !Task.isCancelled, activeAlert?.id == currentID else { return }
      activeAlert = nil
    }
  }
}
