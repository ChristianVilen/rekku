import RekkuProtocol
import SwiftUI

/// The home screen on iPhone: the agents of the Mac.
struct AgentListScreen: View {
  let connection: ServerConnection
  let actions: ActionOutbox
  let newAgent: NewAgentModel
  let handOver: HandOverModel
  var tailnet: Tailnet? = nil
  var onSignInToTailscale: (() -> Void)? = nil
  let onPairAgain: () -> Void
  let onOpenSettings: () -> Void
  var onNewAgent: (ProjectID?) -> Void = { _ in }
  var onOpen: (AgentID) -> Void = { _ in }
  var onDictate: (AgentID) -> Void = { _ in }
  var onOpenPreview: (PreviewTarget) -> Void = { _ in }
  var onOpenChanges: (AgentID) -> Void = { _ in }
  var onOpenFound: (ChatSearchList.Row) -> Void = { _ in }

  var body: some View {
    AgentListContent(
      connection: connection,
      actions: actions,
      newAgent: newAgent,
      handOver: handOver,
      tailnet: tailnet,
      onSignInToTailscale: onSignInToTailscale,
      onOpen: onOpen,
      onDictate: onDictate,
      onOpenPreview: onOpenPreview,
      onOpenChanges: onOpenChanges,
      onOpenFound: onOpenFound,
      onNewAgent: onNewAgent,
      onPairAgain: onPairAgain
    )
    .navigationTitle(connection.hostname ?? "Rekku")
    .navigationBarTitleDisplayMode(.inline)
    .connectionToolbar(connection: connection, onOpenSettings: onOpenSettings)
  }
}

/// The agent list, or why there is none.
struct AgentListContent: View {
  let connection: ServerConnection
  let actions: ActionOutbox
  let newAgent: NewAgentModel
  let handOver: HandOverModel
  var tailnet: Tailnet? = nil
  var onSignInToTailscale: (() -> Void)? = nil
  /// The open chat in the iPad sidebar.
  var selection: Binding<AgentID?>?
  /// The open past chat beside the iPad sidebar.
  var openPastChat: PastChatID?
  let onOpen: (AgentID) -> Void
  var onOpenSecondary: ((AgentID) -> Void)?
  let onDictate: (AgentID) -> Void
  let onOpenPreview: (PreviewTarget) -> Void
  let onOpenChanges: (AgentID) -> Void
  /// Opens a chat that the search found.
  let onOpenFound: (ChatSearchList.Row) -> Void
  /// Opens **New agent** for `project` (unless a start is already sending), or reopens it with
  /// the project already in `newAgent` when `project` is `nil`.
  let onNewAgent: (ProjectID?) -> Void
  let onPairAgain: () -> Void

  var body: some View {
    let displayState = connection.displayState
    ZStack {
      if let tailnet, tailnet.state.blocksConnection {
        TailscaleRequiredView(
          state: tailnet.state,
          hostname: tailnet.hostname,
          onSignIn: onSignInToTailscale)
      } else if connection.state == .unauthorized {
        NotPairedView(onPairAgain: onPairAgain)
      } else if let projects = connection.agentProjects {
        AgentTree(
          projects: projects,
          snoozed: connection.snoozedAgents,
          automations: connection.automations,
          setups: connection.setupsWithoutAgent,
          startableProjects: connection.projects,
          outbox: actions,
          handOver: handOver,
          canAct: connection.isReady,
          selection: selection,
          onOpen: onOpen,
          onOpenSecondary: onOpenSecondary,
          onDictate: onDictate,
          onOpenPreview: onOpenPreview,
          onOpenChanges: onOpenChanges,
          onNewAgent: onNewAgent
        )
        .chatSearch(connection: connection, selected: selectedRow, onOpen: onOpenFound)
        .overlay(alignment: .bottom) {
          ConnectionProblemOverlay(message: displayState.failureMessage)
        }
        .safeAreaInset(edge: .top, spacing: 0) {
          ChasmBanner(chasm: connection.chasm)
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
          AgentListNotices(
            connection: connection, actions: actions, newAgent: newAgent, handOver: handOver,
            onOpenNewAgent: onNewAgent, openPastChat: openPastChat)
        }
      } else if connection.state == .connected, let message = connection.chasm?.ownerMessage {
        ContentUnavailableView {
          Label("No connection to Chasm", systemImage: "exclamationmark.triangle")
        } description: {
          Text(message)
        }
      } else {
        ConnectingListView(problem: displayState.failureMessage)
      }
    }
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .background(Theme.panel, ignoresSafeAreaEdges: .all)
  }

  private var selectedRow: ChatSearchList.Row.ID? {
    openPastChat.map { .chat($0) } ?? selection?.wrappedValue.map { .agent($0) }
  }
}

#if DEBUG
  #Preview("Demo agents") {
    DemoAppPreview { model in
      if let connection = model.connection, let actions = model.actions,
        let newAgent = model.newAgent, let handOver = model.handOver
      {
        NavigationStack {
          AgentListScreen(
            connection: connection, actions: actions, newAgent: newAgent, handOver: handOver,
            onPairAgain: {}, onOpenSettings: {})
        }
      }
    }
  }
#endif
