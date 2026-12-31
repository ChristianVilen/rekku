import RekkuProtocol
import SwiftUI

/// What is under the chat: the open request, then the background tasks, failed actions and queued
/// prompts, the setup of a new worktree, the running turn with Stop, the usage limit, and the compose
/// box.
struct ChatControls: View {
  let chat: ChatModel
  let agent: Agent?
  /// The setup of the agent's new worktree, until it is done.
  let setup: Setup?
  let outbox: ActionOutbox
  let handOver: HandOverModel
  /// The plan of the agent kind that can take over.
  let handOverUsage: PlanUsage?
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

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize
  @State private var editDraftTrigger = 0
  @State private var showsQuickPrompts = false
  @State private var showsSkillPicker = false
  @State private var imageNotice: ImageNotice?
  @State private var gestureFeedback: ComposeGestureFeedback?
  /// The height of everything under the request card.
  @State private var lowerHeight: CGFloat = 0

  var body: some View {
    let request = chat.requests.first
    let compose = chat.compose
    let current = compose.current
    let isEditing = compose.edit != nil
    let isSaving = current.phase == .finishing
    // These bring cards above the box, so the other ones must be smaller.
    let needsSpace =
      request != nil || isEditing || current.conflict != nil || compose.notice != nil
    // With the keyboard, a small part of the queue has no space next to an edit or a conflict. With
    // large text, a conflict needs all of it.
    let hidesPendingCards =
      (isEditing || current.conflict != nil) && availableHeight < 450
      || current.conflict != nil && dynamicTypeSize.isAccessibilitySize
    let meaning = ComposeMeaning(request: request, isEditing: isEditing)
    // The dictation can still write into the content that was in the box before.
    let canSend =
      chat.canAct && current.conflict == nil && !isSaving && dictation.draft === current.box
      && (isEditing || !(request.map(chat.isClosing) ?? false))
    let canPrompt = chat.canAct && request == nil
    // Else a tap on `commit` could steer a running agent by accident.
    let allowsQuickPrompts = chat.turn == nil && request == nil && !isEditing
    let allowsSkills = request == nil && !isEditing && !chat.commands.isEmpty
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
          // With another card or the keyboard, one line is all that fits.
          mostRows: !needsSpace && availableHeight > 420 ? 2 : 1,
          maxHeight: min(max(availableHeight * (needsSpace ? 0.2 : 0.3), 96), 240))
        if !hidesPendingCards {
          PendingCards(
            chat: chat,
            maxHeight: min(max(availableHeight * (needsSpace ? 0.2 : 0.35), 96), 260),
            onEdit: { content in
              chat.draft.restore(content)
              // The draft comes into the box after the edit of a queued prompt.
              if !isEditing { editDraftTrigger += 1 }
            })
        }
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
        if let notice = compose.notice {
          ComposeErrorBanner(
            message: notice, symbolName: "exclamationmark.triangle.fill", showsSettings: false,
            dismissLabel: "Dismiss", onDismiss: { compose.notice = nil })
        }
        if isEditing {
          EditPromptBar(
            isSaving: isSaving, canCancel: chat.canAct,
            blocksAnswer: ComposeMeaning(request: request, isEditing: false).takesAnswer,
            hasChanges: compose.hasEditChanges, onCancel: chat.cancelEdit)
        }
        if let conflict = current.conflict {
          DraftConflictCard(
            isEdit: isEditing, own: current.box.sharedContent, mac: conflict,
            maxTextHeight: min(max(availableHeight * 0.25, 80), 260),
            onOpenImage: { chat.openImage = $0 },
            onChoose: current.choose)
        }
        DictationTranscriptOverlay(draft: dictation.draft, dictator: dictation.dictator) {
          editDraftTrigger += 1
        }
        if request == nil, !isEditing {
          SkillSuggestionsOverlay(
            draft: chat.draft, skills: chat.commands,
            canSend: canPrompt && canSend && chat.draft.readyImages != nil,
            isDictating: dictation.dictator.isActive, onSend: sendWithAttachments)
        }
        ComposeGestureHUD(feedback: gestureFeedback)
        if let agent, chat.turn == nil, request == nil {
          UsageLimitBanner(
            agent: agent, queued: chat.queued, handOver: handOver, targetUsage: handOverUsage)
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
          isSaving: isSaving,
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
    .onChange(of: compose.edit?.id, initial: true) { previous, edit in
      dictation.show(compose.current.box)
      if edit != nil, edit != previous { editDraftTrigger += 1 }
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

  /// Sends a text that takes the place of the text in the box, together with the attachments there.
  private func sendWithAttachments(_ text: String) -> Bool {
    guard let images = chat.draft.readyImages,
      chat.sendPrompt(PromptContent(text: text, images: images, files: chat.draft.files))
    else { return false }
    chat.draft.removeAttachments()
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
  let queued: [QueuedPrompt]
  let handOver: HandOverModel
  let targetUsage: PlanUsage?

  var body: some View {
    if agent.isAtUsageLimit {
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
      VStack(alignment: .leading, spacing: 4) {
        HStack(spacing: 8) {
          Image(systemName: "clock")
            .foregroundStyle(isWaiting ? Theme.waiting : Theme.muted)
            .accessibilityHidden(true)
          Text(text)
            .foregroundStyle(isWaiting ? Theme.waiting : Theme.muted)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .combine)
        if let target = handOver.target(for: agent) {
          let isOnItsWay = handOver.isHandingOver(agent.agent)
          HandOverRow(
            target: target, usage: targetUsage,
            blocker: isOnItsWay ? nil : handOver.blocker(for: agent, queued: queued),
            isOnItsWay: isOnItsWay, canHandOver: handOver.canHandOver(agent, queued: queued),
            onHandOver: { handOver.handOver(agent, from: .chat) })
        }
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
    }
  }
}

/// The button that continues the chat in the other kind of agent, and how much of that plan is used.
private struct HandOverRow: View {
  let target: AgentKind
  let usage: PlanUsage?
  /// Why the button is off. It shows in place of the usage.
  let blocker: String?
  let isOnItsWay: Bool
  let canHandOver: Bool
  let onHandOver: () -> Void

  var body: some View {
    ViewThatFits(in: .horizontal) {
      HStack(spacing: 12) {
        button
        Spacer(minLength: 0)
        detail
      }
      // The button brings its own space for the finger.
      .padding(.bottom, -5)
      VStack(alignment: .leading, spacing: 0) {
        button
        detail
      }
    }
  }

  private var button: some View {
    Button(action: onHandOver) {
      HStack(spacing: 6) {
        if isOnItsWay {
          ProgressView()
            .controlSize(.small)
        }
        Text("Continue in \(target.displayName)")
          .fontWeight(.semibold)
          .multilineTextAlignment(.leading)
      }
      .foregroundStyle(Theme.accent)
      .padding(.horizontal, 12)
      .padding(.vertical, 6)
      .frame(minHeight: 32)
      .overlay {
        RoundedRectangle(cornerRadius: 10)
          .strokeBorder(Theme.accent.opacity(0.5), lineWidth: 1)
      }
      .padding(.vertical, 6)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .disabled(!canHandOver)
    .opacity(canHandOver || isOnItsWay ? 1 : 0.4)
    .accessibilityValue(isOnItsWay ? Text("On its way") : Text(verbatim: ""))
  }

  @ViewBuilder private var detail: some View {
    if let blocker {
      Text(blocker)
        .foregroundStyle(Theme.muted)
    } else if let usage {
      FullestUsage(plan: usage)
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
              editor: chat.compose.editor(of: prompt.prompt), canEdit: chat.compose.edit == nil,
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
