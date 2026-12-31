import RekkuProtocol
import SwiftUI

/// Snooze, wake, archive, rename, and hand over, for the rows of the agent list.
@MainActor
struct AgentListActions {
  let outbox: ActionOutbox
  let handOver: HandOverModel
  /// `false` without a connection to the server and to Chasm.
  let canAct: Bool
  /// Asks the owner for the new title.
  let onRename: (Agent) -> Void
  let onOpenPreview: (PreviewTarget) -> Void
  let onOpenChanges: (AgentID) -> Void

  func canArchive(_ agent: Agent) -> Bool {
    canAct && agent.archiveBlocker == nil
  }

  func archive(_ agent: Agent) {
    outbox.sendOnce(.archive(title: agent.chatTitle), to: agent.agent)
  }

  func snooze(_ agent: Agent, until: Date?) {
    outbox.sendOnce(.snooze(until: until), to: agent.agent)
  }

  func wake(_ agent: Agent) {
    outbox.sendOnce(.wake, to: agent.agent)
  }
}

/// The content of the context menu of an agent.
struct AgentMenu: View {
  let agent: Agent
  let actions: AgentListActions
  let onOpenSecondary: ((AgentID) -> Void)?

  var body: some View {
    if let onOpenSecondary {
      Button("Open side by side", systemImage: "rectangle.split.2x1") {
        onOpenSecondary(agent.agent)
      }
    }
    if let previews = agent.previews, !previews.isEmpty {
      OpenPreviewButton(
        agent: agent.agent, previews: previews, onOpen: actions.onOpenPreview
      )
      .disabled(!actions.canAct)
    }
    Button("Changes", systemImage: "plus.forwardslash.minus") {
      actions.onOpenChanges(agent.agent)
    }
    .disabled(!actions.canAct)
    Button("Rename…", systemImage: "pencil") { actions.onRename(agent) }
      .disabled(!actions.canAct)
    if agent.snoozed {
      Button("Wake", systemImage: "sun.max") { actions.wake(agent) }
        .disabled(!actions.canAct)
    }
    Menu("Snooze", systemImage: "moon.zzz") {
      SnoozeMenuItems { actions.snooze(agent, until: $0) }
    }
    .disabled(!actions.canAct)
    if let target = actions.handOver.target(for: agent) {
      Button {
        actions.handOver.handOver(agent, from: .list)
      } label: {
        Label("Hand over to \(target.displayName)", systemImage: "arrow.left.arrow.right")
        if let blocker = actions.handOver.blocker(for: agent) { Text(blocker) }
      }
      .disabled(!actions.handOver.canHandOver(agent))
    }
    Button {
      actions.archive(agent)
    } label: {
      Label("Archive", systemImage: "archivebox")
      if let blocker = agent.archiveBlocker { Text(blocker) }
    }
    .disabled(!actions.canArchive(agent))
  }
}

/// A view of its own, so that the times are those of the moment when the menu opens.
private struct SnoozeMenuItems: View {
  let onSnooze: (Date?) -> Void

  var body: some View {
    SnoozeButtons(choices: SnoozeChoice.choices(now: .now, calendar: .current), onSnooze: onSnooze)
  }
}

private struct SnoozeButtons: View {
  let choices: [SnoozeChoice]
  let onSnooze: (Date?) -> Void

  var body: some View {
    ForEach(choices) { choice in
      Button(choice.title) { onSnooze(choice.until) }
    }
    Button("Until it needs me") { onSnooze(nil) }
  }
}

extension View {
  /// Asks how long to snooze `agent`, until `choices` is `nil`.
  func snoozeDialog(
    choices: Binding<[SnoozeChoice]?>, agent: Agent, actions: AgentListActions
  ) -> some View {
    modifier(SnoozeDialog(choices: choices, agent: agent, actions: actions))
  }

  /// Asks for the new title of `agent`, until `agent` is `nil`.
  func renameAlert(agent: Binding<Agent?>, outbox: ActionOutbox) -> some View {
    modifier(RenameAlert(agent: agent, outbox: outbox))
  }
}

private struct SnoozeDialog: ViewModifier {
  @Binding var choices: [SnoozeChoice]?
  let agent: Agent
  let actions: AgentListActions

  func body(content: Content) -> some View {
    content
      .confirmationDialog(
        Text("Snooze “\(agent.chatTitle)”"), isPresented: isPresented, titleVisibility: .visible,
        presenting: choices
      ) { choices in
        SnoozeButtons(choices: choices) { actions.snooze(agent, until: $0) }
      }
  }

  private var isPresented: Binding<Bool> {
    Binding(get: { choices != nil }, set: { if !$0 { choices = nil } })
  }
}

private struct RenameAlert: ViewModifier {
  @Binding var agent: Agent?
  let outbox: ActionOutbox

  @State private var title = ""

  func body(content: Content) -> some View {
    content
      .alert("Rename", isPresented: isPresented, presenting: agent) { agent in
        TextField("Title", text: $title)
        Button("Save") { save(agent) }
        Button("Cancel", role: .cancel) {}
      } message: { _ in
        Text("Leave it empty to use the agent's own title.")
      }
      .onChange(of: agent?.agent) {
        if let agent { title = agent.title ?? "" }
      }
      .onChange(of: title) {
        let allowed = title.prefix(unicodeScalars: Self.maxLength)
        if allowed != title { title = allowed }
      }
  }

  /// The server refuses a longer title.
  private static let maxLength = 200

  private var isPresented: Binding<Bool> {
    Binding(get: { agent != nil }, set: { if !$0 { agent = nil } })
  }

  private func save(_ agent: Agent) {
    let title = title.trimmingCharacters(in: .whitespacesAndNewlines)
    outbox.sendOnce(.rename(title: title), to: agent.agent)
  }
}

extension String {
  /// The longest start of the text with at most `count` Unicode scalars, which is how Go counts
  /// characters. It cuts no visible character in two.
  fileprivate func prefix(unicodeScalars count: Int) -> String {
    guard unicodeScalars.count > count else { return self }
    var length = 0
    return String(
      prefix {
        length += $0.unicodeScalars.count
        return length <= count
      })
  }
}
