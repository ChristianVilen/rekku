import RekkuProtocol
import SwiftUI

/// Toolbar control for opening or closing the second chat on iPad.
enum SplitChatAction {
  case openPicker(onSelect: (AgentID) -> Void)
  case close(onClose: () -> Void)
}

/// The live chat of one agent. Give it a new identity for another agent: it opens its chat when
/// it appears and closes it when it goes away.
struct ChatScreen: View {
  let connection: ServerConnection
  let actions: ActionOutbox
  let handOver: HandOverModel
  let visibleAgents: Set<AgentID>
  let showsWaitingToast: Bool
  /// `false` when the limits of the plan already show beside this chat.
  let showsUsage: Bool
  let onSelect: (AgentID) -> Void
  let onOpenPreview: (PreviewTarget) -> Void
  let onOpenChanges: (AgentID) -> Void
  let onDismiss: (() -> Void)?
  let onToggleSidebar: (() -> Void)?
  let splitAction: SplitChatAction?
  let startsDictation: Bool
  let onDictationStarted: () -> Void
  /// The message where the chat must go.
  let foundMessage: FoundChatMessage?
  let onJumpStarted: () -> Void

  @State private var chat: ChatModel
  @State private var dictation: DictationController
  /// A chat opens at its end, and `onScrollGeometryChange` reports only changes after that.
  @State private var isEndVisible = true
  @State private var interruptCount = 0
  @State private var dictationTrigger = 0
  @State private var showsSettings = false
  @State private var markedAutomationRun: AutomationRunID?
  /// The height between the navigation bar and the keyboard.
  @State private var height: CGFloat = 600
  @State private var width: CGFloat = 0
  @ScaledMetric(relativeTo: .caption) private var minWidthForUsage = 560.0
  /// The height of the banners that float over the chat.
  @State private var topOverlayHeight: CGFloat = 0
  @Environment(\.scenePhase) private var scenePhase

  init(
    agent: AgentID,
    connection: ServerConnection,
    actions: ActionOutbox,
    drafts: DraftStore,
    handOver: HandOverModel,
    otherVisibleAgent: AgentID? = nil,
    showsWaitingToast: Bool = true,
    showsUsage: Bool = true,
    onSelect: @escaping (AgentID) -> Void,
    onOpenPreview: @escaping (PreviewTarget) -> Void = { _ in },
    onOpenChanges: @escaping (AgentID) -> Void = { _ in },
    onDismiss: (() -> Void)? = nil,
    onToggleSidebar: (() -> Void)? = nil,
    splitAction: SplitChatAction? = nil,
    startsDictation: Bool = false,
    onDictationStarted: @escaping () -> Void = {},
    foundMessage: FoundChatMessage? = nil,
    onJumpStarted: @escaping () -> Void = {}
  ) {
    self.connection = connection
    self.actions = actions
    self.handOver = handOver
    visibleAgents = Set([agent, otherVisibleAgent].compactMap(\.self))
    self.showsWaitingToast = showsWaitingToast
    self.showsUsage = showsUsage
    self.onSelect = onSelect
    self.onOpenPreview = onOpenPreview
    self.onOpenChanges = onOpenChanges
    self.onDismiss = onDismiss
    self.onToggleSidebar = onToggleSidebar
    self.splitAction = splitAction
    self.startsDictation = startsDictation
    self.onDictationStarted = onDictationStarted
    self.foundMessage = foundMessage
    self.onJumpStarted = onJumpStarted
    let compose = drafts.composer(for: agent)
    _chat = State(
      initialValue: ChatModel(
        agent: agent, connection: connection, actions: actions, compose: compose))
    _dictation = State(initialValue: DictationController(draft: compose.current.box))
  }

  var body: some View {
    let agent = connection.agent(for: chat.agent)
    // Without the stack, SwiftUI makes new insets when `content` changes its branch. The old
    // compose box then disappears and stops the dictation that the new one started.
    ZStack { content }
      .overlay(alignment: .top) {
        VStack(spacing: 0) {
          Rectangle()
            .fill(Theme.border)
            .frame(height: 1)
          ChasmBanner(chasm: connection.chasm)
          if showsWaitingToast {
            WaitingAgentToast(
              connection: connection, visibleAgents: visibleAgents, onJump: onSelect)
          }
        }
        .onGeometryChange(for: CGFloat.self, of: \.size.height) { topOverlayHeight = $0 }
      }
      .safeAreaInset(edge: .bottom, spacing: 0) {
        if chat.problem == nil {
          ChatControls(
            chat: chat,
            agent: agent,
            setup: connection.setup(of: chat.agent),
            outbox: actions,
            handOver: handOver,
            handOverUsage: agent.flatMap(handOver.target).flatMap(connection.usage),
            connectionState: connection.displayState,
            siblings: siblings(of: agent),
            dictation: dictation,
            dictationTrigger: dictationTrigger,
            isOnlyChat: visibleAgents.count == 1,
            availableHeight: height - topOverlayHeight,
            onInterrupt: { interruptCount += 1 },
            onSelect: onSelect
          )
          .background { ControlsBackdrop() }
        }
      }
      .onGeometryChange(for: CGFloat.self, of: \.size.height) { height = $0 }
      .onGeometryChange(for: CGFloat.self, of: \.size.width) { width = $0 }
      .overlay { InterruptFlashOverlay(trigger: interruptCount) }
      .background(Theme.background, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text)
      // Only for the back button menu and VoiceOver. `ChatHeader` takes its place on the screen.
      .navigationTitle(agent?.chatTitle ?? "")
      .navigationBarTitleDisplayMode(.inline)
      .toolbarBackground(Theme.background, for: .navigationBar)
      .toolbarBackgroundVisibility(.visible, for: .navigationBar)
      .toolbar { toolbar(agent: agent) }
      .fullScreenCover(item: $chat.openImage) { ImageViewer(image: $0) }
      .sheet(isPresented: $showsSettings) {
        AgentSettingsSheet(
          settings: chat.settings, agentTitle: agent?.chatTitle ?? "", kind: agent?.kind,
          usage: agent.flatMap { connection.usage(of: $0.kind) }, canAct: chat.canAct,
          onLoadPrompts: chat.hasPromptList ? { try await chat.loadPrompts(before: $0) } : nil,
          onOpenPrompt: chat.jump)
      }
      .onAppear {
        chat.open()
        markAutomationSeenIfNeeded()
      }
      .onDisappear {
        dictation.screenDidDisappear()
        chat.close()
      }
      .onChange(of: connection.automation(for: chat.agent)) { markAutomationSeenIfNeeded() }
      .onChange(of: connection.isReady) { markAutomationSeenIfNeeded() }
      .onChange(of: isEndVisible, initial: true) { reportVisibility() }
      .onChange(of: scenePhase) {
        reportVisibility()
        markAutomationSeenIfNeeded()
      }
      .onChange(of: startsDictation, initial: true) { _, starts in
        guard starts else { return }
        dictationTrigger += 1
        onDictationStarted()
      }
      .onChange(of: foundMessage, initial: true) { _, message in
        guard let message else { return }
        chat.jump(to: message)
        onJumpStarted()
      }
      .onChange(of: agent?.status) { previous, current in
        if previous == .working, current == .waiting {
          AgentHaptics.shared.playWaitingAttention()
        }
      }
      .sensoryFeedback(.success, trigger: agent?.status) { previous, current in
        previous == .working && current == .done
      }
  }

  @ViewBuilder
  private var content: some View {
    if let problem = chat.problem {
      ContentUnavailableView {
        Label("Cannot open the chat", systemImage: "bubble.left.and.exclamationmark.bubble.right")
      } description: {
        Text(problem)
      } actions: {
        if let onDismiss {
          Button("Close", action: onDismiss)
            .buttonStyle(CardButtonStyle(look: .prominent))
        }
      }
    } else if chat.hasLoaded {
      ChatTranscript(
        transcript: chat.transcript, topOverlayHeight: topOverlayHeight,
        isEndVisible: $isEndVisible, onLoadDetail: chat.loadDetail,
        onOpenImage: { chat.openImage = $0 })
    } else {
      ProgressView("Loading the chat")
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
  }

  @ToolbarContentBuilder
  private func toolbar(agent: Agent?) -> some ToolbarContent {
    if let onToggleSidebar {
      ToolbarItem(placement: .topBarLeading) {
        Button("Toggle sidebar", systemImage: "sidebar.left", action: onToggleSidebar)
          .keyboardShortcut("\\", modifiers: .command)
      }
    }
    if let agent {
      ToolbarItem(placement: .principal) {
        ChatHeader(agent: agent, settings: chat.settings) { showsSettings = true }
          .disabled(chat.problem != nil)
      }
    }
    if showsUsage, hasRoomForUsage, let agent, let usage = connection.usage(of: agent.kind) {
      ToolbarItem(placement: .topBarTrailing) {
        UsageSummary(plan: usage) { showsSettings = true }
          .disabled(chat.problem != nil)
      }
      .sharedBackgroundVisibility(.hidden)
    }
    if connection.displayState != .connected, connection.displayState != .idle {
      ToolbarItem(placement: .topBarTrailing) {
        ConnectionStatusView(connection: connection)
      }
    }
    if let agent, agent.hasChanges || agent.previews?.isEmpty == false {
      ToolbarItem(placement: .topBarTrailing) {
        WorktreeToolbarButton(
          agent: agent, onOpenChanges: onOpenChanges, onOpenPreview: onOpenPreview
        )
        .disabled(!connection.isReady)
      }
    }
    if let splitAction {
      ToolbarItem(placement: .topBarTrailing) {
        switch splitAction {
        case .openPicker(let onSelect):
          AgentPickerMenu(
            title: "Open side by side", systemImage: "rectangle.split.2x1",
            projects: connection.agentProjects ?? [], automations: connection.automations,
            excluded: visibleAgents, onSelect: onSelect)
        case .close(let onClose):
          Button("Close this chat", systemImage: "xmark", action: onClose)
        }
      }
    }
  }

  /// In a narrower chat, the usage would take the space of the title and the model. The text of the
  /// navigation bar stops to grow at `xxLarge`.
  private var hasRoomForUsage: Bool {
    width >= min(minWidthForUsage, 720)
  }

  private func reportVisibility() {
    chat.setVisibility(isEndVisible: isEndVisible, isAppActive: scenePhase == .active)
  }

  private func markAutomationSeenIfNeeded() {
    guard connection.isReady, scenePhase == .active,
      let run = connection.automation(for: chat.agent),
      let runID = run.run, !run.seen,
      markedAutomationRun != runID
    else { return }
    markedAutomationRun = runID
    guard let sent = actions.markAutomationSeen(runID) else {
      markedAutomationRun = nil
      return
    }
    Task {
      let worked = await sent.value
      guard !worked, markedAutomationRun == runID else { return }
      markedAutomationRun = nil
    }
  }

  /// The agents of the same project, in the order of the list. A snoozed agent has no place there.
  private func siblings(of agent: Agent?) -> [SiblingAgent] {
    guard let agent, !agent.snoozed,
      let project = connection.agentProjects?.first(where: { $0.id == agent.projectGroup })
    else { return [] }
    return project.agents.map {
      SiblingAgent(
        agent: $0.agent, title: $0.chatTitle, status: $0.status, isCurrent: $0.id == agent.id)
    }
  }
}

#if DEBUG
  #Preview("Working") {
    DemoChatPreview(agent: DemoMac.workingAgent)
  }

  #Preview("Approval") {
    DemoChatPreview(agent: DemoMac.approvalAgent)
  }

  #Preview("Question") {
    DemoChatPreview(agent: DemoMac.questionAgent)
  }

  #Preview("Several questions") {
    DemoChatPreview(agent: DemoMac.questionsAgent)
  }
#endif
