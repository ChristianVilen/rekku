import RekkuProtocol
import SwiftUI

/// What is under the chat: the open request, then the background tasks, failed actions and queued
/// prompts, the setup of a new worktree, the running turn with Stop, and the compose box.
struct ChatControls: View {
  let chat: ChatModel
  let agent: Agent?
  /// The setup of the agent's new worktree, until it is done.
  let setup: Setup?
  let outbox: ActionOutbox
  let connectionState: ConnectionState
  let siblings: [SiblingAgent]
  let dictation: DictationController
  let dictationTrigger: Int
  /// `false` in the split view, where two compose boxes are on the screen.
  let isOnlyChat: Bool
  /// The height for the chat and these controls, without the keyboard and the banners at the top.
  let availableHeight: CGFloat
  let onInterrupt: () -> Void
  let onSelect: (AgentID) -> Void

  @State private var editDraftTrigger = 0
  @State private var showsQuickPrompts = false
  @State private var showsSkillPicker = false
  @State private var imageNotice: ImageNotice?
  @State private var gestureFeedback: ComposeGestureFeedback?
  /// The height of everything under the request card.
  @State private var lowerHeight: CGFloat = 0

  var body: some View {
    let request = chat.requests.first
    let meaning = ComposeMeaning(request: request)
    let canSend = chat.canAct && !(request.map(chat.isClosing) ?? false)
    let canPrompt = chat.canAct && request == nil
    // Else a tap on `commit` could steer a running agent by accident.
    let allowsQuickPrompts = chat.turn == nil && request == nil
    let allowsSkills = request == nil && !chat.commands.isEmpty
    // Each part brings its own space below it, because most of them are empty most of the time.
    VStack(spacing: 0) {
      ReconnectingNotice(isConnecting: connectionState == .connecting)
      if let request {
        RequestCard(
          chat: chat, request: request, requestCount: chat.requests.count,
          // A small part of the chat stays on the screen.
          maxHeight: max(availableHeight - lowerHeight - 96, 100),
          heightBelow: lowerHeight.rounded()
        )
        .id(request.id)
        .padding(.bottom, 8)
      }
      VStack(spacing: 0) {
        DictationErrorOverlay(dictator: dictation.dictator)
        ImageNoticeOverlay(notice: $imageNotice)
        // Above the other cards, so that its Stop is far from Send and from the Stop of the turn.
        RunningTasksList(
          chat: chat,
          // With a request or the keyboard, one line is all that fits.
          mostRows: request == nil && availableHeight > 420 ? 2 : 1,
          maxHeight: min(max(availableHeight * (request == nil ? 0.3 : 0.2), 96), 240))
        PendingCards(
          chat: chat,
          // With a request, its card needs the space.
          maxHeight: min(max(availableHeight * (request == nil ? 0.35 : 0.2), 96), 260),
          onEdit: { content in
            chat.draft.restore(content)
            editDraftTrigger += 1
          })
        if let setup {
          SetupCard(setup: setup, outbox: outbox, canAct: chat.canAct)
            .padding(.bottom, 8)
        }
        if let turn = chat.turn {
          RunningTurnRow(
            since: chat.turnSince, isWaiting: request != nil,
            canStop: chat.canInterrupt
          ) {
            if chat.interrupt(turn) { onInterrupt() }
          }
          .padding(.bottom, 8)
        }
        DictationTranscriptOverlay(draft: chat.draft, dictator: dictation.dictator) {
          editDraftTrigger += 1
        }
        if request == nil {
          SkillSuggestionsOverlay(
            draft: chat.draft, skills: chat.commands,
            canSend: canPrompt && chat.draft.readyImages != nil,
            isDictating: dictation.dictator.isActive, onSend: sendWithImages)
        }
        ComposeGestureHUD(feedback: gestureFeedback)
        if let agent, chat.turn == nil, request == nil {
          UsageLimitBanner(agent: agent)
        }
        if let agent, allowsQuickPrompts {
          QuickPromptsOverlay(
            agent: agent, isEnabled: canPrompt, showsQuickPrompts: $showsQuickPrompts,
            onSend: { text in
              // The turn can start between the last redraw and the tap.
              guard chat.turn == nil else { return }
              chat.sendPrompt(PromptContent(text: text))
            },
            onInsertDraft: { text in
              chat.draft.restore(PromptContent(text: text))
              editDraftTrigger += 1
            })
        }
        ComposeBox(
          dictation: dictation,
          canSend: canSend,
          meaning: meaning,
          isTurnRunning: chat.turn != nil,
          needsFocusForShortcuts: !isOnlyChat,
          showsQuickPrompts: showsQuickPrompts,
          siblingAgents: siblings,
          contextualStrings: contextualStrings,
          editDraftTrigger: editDraftTrigger,
          autoDictateTrigger: dictationTrigger,
          requestChanges: { chat.requestChanges },
          imageNotice: $imageNotice,
          onSend: { chat.send($0, as: $1, mode: $2) },
          onOpenImage: { chat.openImage = $0 },
          onSelectSibling: onSelect,
          onToggleQuickPrompts: allowsQuickPrompts ? { showsQuickPrompts.toggle() } : nil,
          onOpenSkills: allowsSkills ? { showsSkillPicker = true } : nil,
          onGestureFeedback: { gestureFeedback = $0 })
      }
      .onGeometryChange(for: CGFloat.self, of: \.size.height) { lowerHeight = $0 }
    }
    .padding(.horizontal, 12)
    .padding(.vertical, 8)
    .frame(maxWidth: ChatLayout.maxWidth)
    .frame(maxWidth: .infinity)
    // Else the prompts come back by themselves when the turn ends.
    .onChange(of: allowsQuickPrompts) { _, isAllowed in
      if !isAllowed { showsQuickPrompts = false }
    }
    .sheet(isPresented: $showsSkillPicker) {
      SkillPickerSheet(
        skills: chat.commands,
        canSendNow: canPrompt,
        onInsert: { skill in
          chat.draft.typed = SkillMatcher.insert(skill.name, into: chat.draft.typed)
        },
        onSendNow: { chat.sendPrompt(PromptContent(text: "/\($0.name)")) })
    }
  }

  /// Sends a text that takes the place of the text in the box, together with the images there.
  private func sendWithImages(_ text: String) -> Bool {
    guard let images = chat.draft.readyImages,
      chat.sendPrompt(PromptContent(text: text, images: images))
    else { return false }
    chat.draft.removeAllImages()
    return true
  }

  private var contextualStrings: [String] {
    [agent?.project, agent?.worktree, agent?.branch].compactMap(\.self).filter { !$0.isEmpty }
      + chat.commands.map(\.name)
  }
}

enum ChatLayout {
  /// Wider lines are hard to read on iPad.
  static let maxWidth: CGFloat = 760
}

private struct UsageLimitBanner: View {
  let agent: Agent

  private var showsBanner: Bool {
    agent.usageLimit != nil || (agent.status == .waiting && agent.reason == .rateLimited)
  }

  var body: some View {
    if showsBanner {
      let now = Date.now
      let dates = agent.usageLimitRefreshDates(now: now)
      if !dates.isEmpty {
        TimelineView(.explicit(dates)) { context in
          banner(now: context.date)
        }
      } else {
        banner(now: now)
      }
    }
  }

  @ViewBuilder
  private func banner(now: Date) -> some View {
    if let text = agent.usageLimitBannerText(now: now) {
      let isWaiting = agent.status == .waiting
      HStack(spacing: 8) {
        Image(systemName: "clock")
          .foregroundStyle(isWaiting ? Theme.waiting : Theme.muted)
          .accessibilityHidden(true)
        Text(text)
          .foregroundStyle(isWaiting ? Theme.waiting : Theme.muted)
          .frame(maxWidth: .infinity, alignment: .leading)
      }
      .font(.footnote)
      .padding(.horizontal, 12)
      .padding(.vertical, 9)
      .background(Theme.panel, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(isWaiting ? Theme.waiting.opacity(0.45) : Theme.border, lineWidth: 1)
          .allowsHitTesting(false)
      }
      .padding(.bottom, 8)
      .accessibilityElement(children: .combine)
    }
  }
}

/// The failed actions and the queued prompts. Many of them scroll, so that the chat and the
/// compose box stay on the screen.
///
/// When a card comes or goes, another one can move under the finger. So the buttons are off for half
/// a second.
private struct PendingCards: View {
  let chat: ChatModel
  let maxHeight: CGFloat
  let onEdit: (PromptContent) -> Void

  @State private var armedCards: [ActionID]?

  var body: some View {
    let failures = chat.failures
    let cards = failures.map(\.id) + chat.queued.map(\.prompt)
    if !failures.isEmpty || !chat.queued.isEmpty {
      FittingScrollView(maxHeight: maxHeight) {
        VStack(spacing: 8) {
          ForEach(failures) { failure in
            FailedActionCard(
              failure: failure,
              canRetry: chat.canRetry(failure),
              onRetry: { chat.retry(failure) },
              onEdit: { content in
                chat.dismiss(failure)
                onEdit(content)
              },
              onOpenImage: { chat.openImage = $0 },
              onDismiss: { chat.dismiss(failure) })
          }
          QueueNoteLine(chat: chat)
          ForEach(chat.queued) { prompt in
            QueuedPromptCard(
              prompt: prompt, canChange: chat.canAct,
              onChange: { chat.changeQueued(prompt, $0) },
              onOpenImage: { chat.openImage = $0 })
          }
        }
        .disabled(armedCards != cards)
      }
      .arm($armedCards, for: cards)
      .clipShape(.rect(cornerRadius: 12))
      .padding(.bottom, 8)
    }
  }
}

/// How many prompts wait in the queue, and why.
private struct QueueNoteLine: View {
  let chat: ChatModel

  var body: some View {
    let count = chat.queued.count { $0.state == .queued }
    if let note = chat.queueNote, count > 0 {
      Text("\(count) queued · \(note)")
        .font(.footnote)
        .foregroundStyle(chat.queueStuck ? Theme.waiting : Theme.muted)
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 14)
    }
  }
}
