import RekkuProtocol
import SwiftUI
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "ui")

/// The welcome screen when this device is not paired, else the agent list and the chat screen.
struct RootView: View {
  @Bindable var model: AppModel

  var body: some View {
    Group {
      if let connection = model.connection, let actions = model.actions,
        let newAgent = model.newAgent, let host = model.currentHost
      {
        ConnectedRootView(
          connection: connection,
          secondaryConnection: model.secondaryConnection,
          actions: actions,
          drafts: model.drafts,
          unsentTexts: model.unsentTexts,
          newAgent: newAgent,
          host: host,
          push: model.push,
          liveActivity: model.liveActivity,
          tailnet: model.tailnet,
          pendingLink: $model.pendingLink,
          onEnsureSecondaryConnection: { _ = model.ensureSecondaryConnection() },
          onCloseSecondaryConnection: { model.closeSecondaryConnection() },
          onUnpair: { model.unpair() },
          onSignInToTailscale: { model.signInToTailscale() },
          onSignOutOfTailscale: { model.signOutOfTailscale() }
        )
        // Open chats belong to the connection, so a new one starts at the list.
        .id(ObjectIdentifier(connection))
      } else {
        WelcomeView(
          pairing: model.pairing,
          tailnet: model.tailnet,
          onPair: { model.pair(with: $0) },
          onCancel: { model.cancelPairing() })
      }
    }
    .sheet(item: $model.presentedSignInURL, onDismiss: { model.handleSignInSheetDismissed() }) {
      signIn in
      SafariSignInSheet(url: signIn.url) {
        model.presentedSignInURL = nil
      }
      .ignoresSafeArea()
    }
    .pairingDialog(
      model.pairingDialog, currentHost: model.currentHost?.host, tailnet: model.tailnet,
      actions: PairingDialogActions(
        onPair: { model.pair(with: $0) },
        onCancelQuestion: { model.cancelPairingQuestion() },
        onCancelPairing: { model.cancelPairing() },
        onDismissFailure: { model.dismissPairingFailure() })
    )
    .environment(\.imageStore, model.images)
    .onOpenURL { model.handleOpenURL($0) }
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
  }
}

private struct ConnectedRootView: View {
  let connection: ServerConnection
  let secondaryConnection: ServerConnection?
  let actions: ActionOutbox
  let drafts: DraftStore
  let unsentTexts: UnsentTexts
  let newAgent: NewAgentModel
  let host: PairedHost
  let push: PushManager
  let liveActivity: LiveActivityManager
  let tailnet: Tailnet?
  @Binding var pendingLink: PanelLink?
  let onEnsureSecondaryConnection: () -> Void
  let onCloseSecondaryConnection: () -> Void
  let onUnpair: () -> Void
  let onSignInToTailscale: () -> Void
  let onSignOutOfTailscale: () -> Void

  @Environment(\.horizontalSizeClass) private var horizontalSizeClass

  /// The chat on iPhone, or the first of the chats on iPad.
  @State private var openAgent: AgentID?
  /// The second chat on iPad. Never the same agent as `openAgent`: they would share one draft.
  @State private var secondaryAgent: AgentID?
  /// The chat that must start dictation when it opens.
  @State private var dictationAgent: AgentID?
  /// `true` when two chats fit beside the sidebar.
  @State private var canSplit = false
  @State private var showsSettings = false
  @State private var showsNewAgent = false
  /// Here and not in a chat, so that the preview stays when the layout or the chat goes away.
  @State private var openPreview: PreviewTarget?
  /// Here for the same reason.
  @State private var openChanges: ChangesTarget?
  @AppStorage("isSidebarOpen") private var isSidebarOpen = true
  @AppStorage("sidebarWidth") private var sidebarWidth: Double = SidebarMetrics.defaultWidth

  var body: some View {
    Group {
      if horizontalSizeClass == .regular {
        regularLayout
      } else {
        compactLayout
      }
    }
    .background {
      AgentShortcuts { position in
        let agents = connection.agentProjects?.agents ?? []
        guard agents.indices.contains(position - 1) else { return }
        show(agents[position - 1].agent)
      }
    }
    .sheet(isPresented: $showsSettings) {
      SettingsSheet(
        host: host,
        hostname: connection.hostname,
        serverVersion: connection.serverVersion,
        isConnected: connection.state == .connected,
        awake: connection.awake,
        push: push,
        liveActivity: liveActivity,
        onSetAwake: setAwake,
        onUnpair: onUnpair,
        tailnet: tailnet,
        onSignOutOfTailscale: tailnet != nil ? onSignOutOfTailscale : nil)
    }
    .sheet(isPresented: $showsNewAgent) {
      NewAgentSheet(model: newAgent, connection: connection)
    }
    .fullScreenCover(item: $openPreview) { target in
      PreviewScreen(target: target, connection: connection, tailnet: tailnet)
    }
    .fullScreenCover(item: $openChanges) { target in
      ChangesScreen(target: target, connection: connection)
    }
    .onChange(of: newAgent.agentToOpen, initial: true) { _, agent in
      guard let agent else { return }
      newAgent.agentToOpen = nil
      show(agent)
    }
    .onChange(of: openAgent) { _, agent in
      if agent != nil { newAgent.ownerWentOn() }
    }
    .onChange(of: secondaryAgent) { _, agent in
      if agent != nil { newAgent.ownerWentOn() }
    }
    .onChange(of: horizontalSizeClass) { _, newSizeClass in
      if newSizeClass != .regular { closeSecondaryChat() }
    }
    .onChange(of: pendingLink, initial: true) { _, _ in
      openPendingLinkIfReady()
    }
    .onChange(of: connection.state) { _, _ in
      openPendingLinkIfReady()
    }
    .followsArchives(of: actions, onArchived: closeChat)
    .modifier(
      UnsentTextRestorer(
        unsentTexts: unsentTexts, drafts: drafts,
        openAgents: [openAgent, secondaryAgent].compactMap(\.self))
    )
    .modifier(
      TailnetNavigationResetModifier(tailnet: tailnet) {
        openAgent = nil
        closeSecondaryChat()
        // They would hide the Tailscale sign-in.
        showsSettings = false
        openPreview = nil
        openChanges = nil
        showsNewAgent = false
      })
  }

  private func setAwake(_ seconds: Int) {
    let task = connection.setAwake(seconds: seconds)
    Task {
      do {
        try await task.value
      } catch {
        logger.error("setAwake failed: \(error.localizedDescription, privacy: .public)")
      }
    }
  }

  /// Opens **New agent** for `project` (unless a start is already sending), or reopens it with
  /// the project already in `newAgent` when `project` is `nil`.
  private func openNewAgent(in project: ProjectID?) {
    if let project { newAgent.chooseProject(project) }
    showsNewAgent = true
  }

  /// Opens a chat on iPhone, or in the first column on iPad.
  private func show(_ agent: AgentID, dictate: Bool = false) {
    dictationAgent = dictate ? agent : nil
    if secondaryAgent == agent { closeSecondaryChat() }
    openAgent = agent
  }

  /// Closes the chat of an agent that left the list. On iPad, the other chat takes its place.
  private func closeChat(of agent: AgentID) {
    if secondaryAgent == agent {
      closeSecondaryChat()
    } else if openAgent == agent {
      if let secondaryAgent { show(secondaryAgent) } else { openAgent = nil }
    }
  }

  private var navigationPath: Binding<[AgentID]> {
    Binding(
      get: { openAgent.map { [$0] } ?? [] },
      set: { openAgent = $0.last })
  }

  /// The list writes its selection here, so this must do the same as a tap.
  private var sidebarSelection: Binding<AgentID?> {
    Binding(
      get: { openAgent },
      set: { agent in
        guard agent != openAgent else { return }
        if let agent { show(agent) } else { openAgent = nil }
      })
  }

  private var compactLayout: some View {
    NavigationStack(path: navigationPath) {
      AgentListScreen(
        connection: connection,
        actions: actions,
        newAgent: newAgent,
        tailnet: tailnet,
        onSignInToTailscale: onSignInToTailscale,
        onPairAgain: onUnpair,
        onOpenSettings: { showsSettings = true },
        onNewAgent: openNewAgent,
        onOpen: { show($0) },
        onDictate: { show($0, dictate: true) },
        onOpenPreview: { openPreview = $0 },
        onOpenChanges: { openChanges = ChangesTarget(agent: $0) }
      )
      .navigationDestination(for: AgentID.self) { agent in
        ChatScreen(
          agent: agent,
          connection: connection,
          actions: actions,
          drafts: drafts,
          onSelect: { show($0) },
          onOpenPreview: { openPreview = $0 },
          onOpenChanges: { openChanges = ChangesTarget(agent: $0) },
          startsDictation: dictationAgent == agent,
          onDictationStarted: { dictationAgent = nil }
        )
        // Another agent is another chat, with its own state and its own place in the text.
        .id(agent)
      }
    }
  }

  private var regularLayout: some View {
    ResizableSplitView(
      isSidebarOpen: $isSidebarOpen,
      sidebarWidth: $sidebarWidth
    ) {
      NavigationStack {
        SidebarView(
          connection: connection,
          actions: actions,
          newAgent: newAgent,
          tailnet: tailnet,
          onSignInToTailscale: onSignInToTailscale,
          selectedAgent: sidebarSelection,
          onOpen: { show($0) },
          onOpenSecondary: canSplit ? { openSecondaryChat($0) } : nil,
          onPairAgain: onUnpair,
          onOpenSettings: { showsSettings = true },
          onNewAgent: openNewAgent,
          onDictate: { show($0, dictate: true) },
          onOpenPreview: { openPreview = $0 },
          onOpenChanges: { openChanges = ChangesTarget(agent: $0) })
      }
    } detail: {
      GeometryReader { detailGeometry in
        let canSplit = detailGeometry.size.width >= 680
        let showsSecondary = canSplit && openAgent != nil && secondaryAgent != nil

        HStack(spacing: 0) {
          NavigationStack {
            if let openAgent {
              ChatScreen(
                agent: openAgent,
                connection: connection,
                actions: actions,
                drafts: drafts,
                otherVisibleAgent: showsSecondary ? secondaryAgent : nil,
                onSelect: { show($0) },
                onOpenPreview: { openPreview = $0 },
                onOpenChanges: { openChanges = ChangesTarget(agent: $0) },
                onDismiss: { self.openAgent = nil },
                onToggleSidebar: toggleSidebar,
                splitAction: canSplit && !showsSecondary
                  ? .openPicker(onSelect: openSecondaryChat)
                  : nil,
                startsDictation: dictationAgent == openAgent,
                onDictationStarted: { dictationAgent = nil }
              )
              .id(openAgent)
            } else {
              ContentUnavailableView {
                VStack(spacing: 12) {
                  RekkuMark(lineWidth: 3)
                    .frame(width: 64, height: 64)
                    .foregroundStyle(Theme.accent)
                  Text("Select an agent")
                }
              } description: {
                Text("Choose an agent from the sidebar.")
              }
              .frame(maxWidth: .infinity, maxHeight: .infinity)
              .background(Theme.background, ignoresSafeAreaEdges: .all)
              .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                  Button(action: toggleSidebar) {
                    Label("Toggle sidebar", systemImage: "sidebar.left")
                  }
                  .keyboardShortcut("\\", modifiers: .command)
                }
              }
            }
          }
          .frame(maxWidth: .infinity, maxHeight: .infinity)

          if showsSecondary, let secondaryAgent, let secondaryConnection {
            Rectangle()
              .fill(Theme.border)
              .frame(width: 1)
              .ignoresSafeArea()
            NavigationStack {
              ChatScreen(
                agent: secondaryAgent,
                connection: secondaryConnection,
                actions: actions,
                drafts: drafts,
                otherVisibleAgent: openAgent,
                showsWaitingToast: false,
                onSelect: { agent in
                  if agent != openAgent { self.secondaryAgent = agent }
                },
                onOpenPreview: { openPreview = $0 },
                onOpenChanges: { openChanges = ChangesTarget(agent: $0) },
                onDismiss: closeSecondaryChat,
                splitAction: .close(onClose: closeSecondaryChat)
              )
              .id(secondaryAgent)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
          }
        }
        .onChange(of: canSplit, initial: true) { _, canSplit in self.canSplit = canSplit }
      }
    }
  }

  private func openSecondaryChat(_ agent: AgentID) {
    if openAgent == nil || openAgent == agent {
      show(agent)
      return
    }
    onEnsureSecondaryConnection()
    withAnimation(.spring(duration: 0.25, bounce: 0)) {
      secondaryAgent = agent
    }
  }

  private func closeSecondaryChat() {
    withAnimation(.spring(duration: 0.25, bounce: 0)) {
      secondaryAgent = nil
    }
    onCloseSecondaryConnection()
  }

  private func toggleSidebar() {
    withAnimation(.spring(duration: 0.25, bounce: 0)) {
      isSidebarOpen.toggle()
    }
  }

  private func openPendingLinkIfReady() {
    switch pendingLink {
    case .agent(let agent):
      // A chat needs a live connection. Until then the link stays pending, and the
      // connection-state change tries again.
      guard connection.state == .connected else { return }
      pendingLink = nil
      showsSettings = false
      showsNewAgent = false
      openPreview = nil
      openChanges = nil
      show(agent)
    case .agents:
      pendingLink = nil
      showsSettings = false
      showsNewAgent = false
      openPreview = nil
      openChanges = nil
      if horizontalSizeClass == .regular {
        // On iPad the sidebar is the agent list.
        if !isSidebarOpen { toggleSidebar() }
      } else {
        openAgent = nil
      }
    case nil:
      break
    }
  }
}

/// Moves the texts that a notification could not send into the drafts of the open chats. Not in the
/// background and not for a closed chat: a draft is only in memory, so the text must stay on disk
/// until the owner sees it.
private struct UnsentTextRestorer: ViewModifier {
  let unsentTexts: UnsentTexts
  let drafts: DraftStore
  let openAgents: [AgentID]

  @Environment(\.scenePhase) private var scenePhase

  func body(content: Content) -> some View {
    let failed = scenePhase == .active ? unsentTexts.failed(for: openAgents) : []
    content.onChange(of: failed, initial: true) { _, items in
      // `restore` puts each text before the ones that are there.
      for item in items.reversed() {
        drafts.draft(for: item.agent).restore(PromptContent(text: item.text))
        unsentTexts.remove(item.id)
      }
    }
  }
}

private struct TailnetNavigationResetModifier: ViewModifier {
  let tailnet: Tailnet?
  let onBlocked: () -> Void

  func body(content: Content) -> some View {
    content.onChange(of: tailnet?.state) { _, newState in
      if newState?.blocksConnection == true {
        onBlocked()
      }
    }
  }
}

private struct SidebarView: View {
  let connection: ServerConnection
  let actions: ActionOutbox
  let newAgent: NewAgentModel
  let tailnet: Tailnet?
  let onSignInToTailscale: () -> Void
  @Binding var selectedAgent: AgentID?
  let onOpen: (AgentID) -> Void
  let onOpenSecondary: ((AgentID) -> Void)?
  let onPairAgain: () -> Void
  let onOpenSettings: () -> Void
  let onNewAgent: (ProjectID?) -> Void
  let onDictate: (AgentID) -> Void
  let onOpenPreview: (PreviewTarget) -> Void
  let onOpenChanges: (AgentID) -> Void

  var body: some View {
    AgentListContent(
      connection: connection,
      actions: actions,
      newAgent: newAgent,
      tailnet: tailnet,
      onSignInToTailscale: onSignInToTailscale,
      selection: $selectedAgent,
      onOpen: onOpen,
      onOpenSecondary: onOpenSecondary,
      onDictate: onDictate,
      onOpenPreview: onOpenPreview,
      onOpenChanges: onOpenChanges,
      onNewAgent: onNewAgent,
      onPairAgain: onPairAgain
    )
    .frame(maxWidth: .infinity, maxHeight: .infinity)
    .navigationTitle(connection.hostname ?? "Rekku")
    .navigationBarTitleDisplayMode(.inline)
    .connectionToolbar(connection: connection, onOpenSettings: onOpenSettings)
  }
}

/// Command-1 to Command-9 open the agents in the order of the list.
private struct AgentShortcuts: View {
  let onSelectPosition: (Int) -> Void

  var body: some View {
    ZStack {
      ForEach(1..<10) { position in
        Button("Agent \(position)") {
          onSelectPosition(position)
        }
        .keyboardShortcut(KeyEquivalent(Character("\(position)")), modifiers: .command)
      }
    }
    .frame(width: 0, height: 0)
    .opacity(0)
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }
}

#if DEBUG
  #Preview("Paired") {
    DemoAppPreview { model in
      RootView(model: model)
    }
  }

  #Preview("Unpaired") {
    RootView(model: .demo(paired: false))
  }
#endif
