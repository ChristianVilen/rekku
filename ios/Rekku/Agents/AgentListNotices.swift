import RekkuProtocol
import SwiftUI

/// Under the agent list: the actions of the list that failed, the new agents that did not start or
/// did not appear, and the last archive with **Undo**.
struct AgentListNotices: View {
  let connection: ServerConnection
  let actions: ActionOutbox
  let newAgent: NewAgentModel
  let handOver: HandOverModel
  /// Opens the sheet **New agent** with its draft.
  let onOpenNewAgent: (ProjectID?) -> Void
  /// The past chat beside the list on iPad. Its screen shows its own failure.
  var openPastChat: PastChatID?

  @State private var openImage: ChatImage?
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    let failures = actions.listFailures.filter {
      $0.action.pastChat == nil || $0.action.pastChat != openPastChat
    }
    let startProblem = newAgent.listProblem
    let lateStarts = newAgent.starts.filter(\.isLate)
    let lateHandOvers = handOver.handOvers.filter { $0.stage == .late }
    let hasProblems =
      !failures.isEmpty || startProblem != nil || !lateStarts.isEmpty || !lateHandOvers.isEmpty
    let archive = actions.undoableArchive
    let restore = actions.entries.last { $0.problem == nil && $0.action.isUnarchive }
    ZStack(alignment: .bottom) {
      if hasProblems || archive != nil || restore != nil {
        VStack(spacing: 8) {
          if hasProblems {
            FittingScrollView(maxHeight: 260) {
              VStack(spacing: 8) {
                if let startProblem {
                  ProblemCard(
                    title: String(localized: "The new agent did not start"),
                    message: startProblem.message
                  ) {
                    Button("Edit") { onOpenNewAgent(startProblem.project) }
                    Button("Dismiss") { newAgent.dismissProblem() }
                  }
                }
                ForEach(lateStarts) { start in
                  let canEdit =
                    newAgent.sending == nil
                    && connection.projects.contains { $0.project == start.request.project }
                  ProblemCard(
                    title: String(localized: "The new agent did not appear"),
                    subtitle: start.request.projectName,
                    message: String(
                      localized: "Its prompt is still here. Look at the Mac before you try again."),
                    content: start.request.prompt, onOpenImage: { openImage = $0 }
                  ) {
                    Button("Edit") {
                      if newAgent.takeBack(start) { onOpenNewAgent(nil) }
                    }
                    .disabled(!canEdit)
                    Button("Dismiss") { newAgent.forget(start.id) }
                  }
                }
                ForEach(lateHandOvers) { late in
                  ProblemCard(
                    title: String(
                      localized: "The new chat in \(late.target.displayName) is not here yet"),
                    subtitle: late.title,
                    message: String(
                      localized:
                        "Chasm took the handover. The chat comes into this list when it is ready.")
                  ) {
                    Button("Dismiss") { handOver.hide(late.id) }
                  }
                }
                ForEach(failures) { failure in
                  FailedActionCard(
                    failure: failure,
                    agentTitle: failure.action.title
                      ?? failure.action.agent.flatMap(connection.agent)?.chatTitle,
                    canRetry: connection.isReady,
                    onRetry: { actions.retry(failure.id) },
                    onEdit: { _ in },
                    onOpenImage: { _ in },
                    onDismiss: { actions.dismiss(failure.id) })
                }
              }
            }
          }
          if let archive {
            ArchivedCard(
              title: archive.action.title ?? "", onUndo: { actions.undoArchive() }
            )
            .id(archive.id)
          } else if let restore {
            RestoringCard(title: restore.action.title ?? "")
          }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .frame(maxWidth: .infinity)
    .fullScreenCover(item: $openImage) { ImageViewer(image: $0) }
    .animation(.spring(duration: 0.22, bounce: 0), value: failures)
    .animation(.spring(duration: 0.22, bounce: 0), value: startProblem)
    .animation(.spring(duration: 0.22, bounce: 0), value: lateStarts)
    .animation(.spring(duration: 0.22, bounce: 0), value: lateHandOvers)
    .animation(.spring(duration: 0.22, bounce: 0), value: archive)
    .animation(.spring(duration: 0.22, bounce: 0), value: restore)
  }
}

private struct ArchivedCard: View {
  let title: String
  let onUndo: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let isLarge = dynamicTypeSize.isAccessibilitySize
    let layout =
      isLarge
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
      : AnyLayout(HStackLayout(spacing: 4))
    layout {
      Text("Archived \(title)")
        .font(.subheadline)
        .lineLimit(isLarge ? 3 : 1)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.top, isLarge ? 12 : 0)
      Button("Undo", action: onUndo)
        .buttonStyle(CardTextButtonStyle())
        .padding(.leading, isLarge ? -10 : 0)
    }
    .padding(.leading, 14)
    .padding(.trailing, 4)
    .floatingCard()
    .onAppear {
      AccessibilityNotification.Announcement(String(localized: "Archived \(title)")).post()
    }
  }
}

/// While Chasm still stops the agent, the undo has to wait.
private struct RestoringCard: View {
  let title: String

  var body: some View {
    HStack(spacing: 10) {
      ProgressView()
        .controlSize(.small)
      Text("Restoring \(title)")
        .font(.subheadline)
        .lineLimit(1)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
    .padding(.horizontal, 14)
    .frame(minHeight: 44)
    .floatingCard()
    .accessibilityElement(children: .combine)
  }
}

extension View {
  /// Calls `onArchived` after an archive from this device, and offers **Undo** for a few seconds.
  func followsArchives(
    of actions: ActionOutbox, onArchived: @escaping (AgentID) -> Void
  ) -> some View {
    modifier(ArchiveFollower(actions: actions, onArchived: onArchived))
  }
}

private struct ArchiveFollower: ViewModifier {
  let actions: ActionOutbox
  let onArchived: (AgentID) -> Void

  @Environment(\.accessibilityVoiceOverEnabled) private var isVoiceOverOn

  func body(content: Content) -> some View {
    content.task(id: actions.undoableArchive?.id) {
      guard let archive = actions.undoableArchive else { return }
      if let agent = archive.action.agent { onArchived(agent) }
      // With VoiceOver, it takes longer to find the button at the end of the list.
      try? await Task.sleep(for: .seconds(isVoiceOverOn ? 30 : 6))
      guard !Task.isCancelled else { return }
      actions.forgetArchive(archive.id)
    }
  }
}
