import RekkuProtocol
import SwiftUI

/// A voice-first text box for the agent. When empty, the primary button starts dictation without
/// opening the software keyboard. Return makes a new line. The send button and Command-Return send.
///
/// `onSend` gets the content with what the tapped button said. When it takes the content, the box
/// clears and hides the keyboard. When it returns `false`, the content stays. The content of an edit
/// always stays, because the screen puts the draft back when the edit ends.
struct ComposeBox: View {
  @Bindable var dictation: DictationController
  let canSend: Bool
  var meaning = ComposeMeaning.prompt
  /// `true` while the Mac takes the edit of a queued prompt. Then the content must not change.
  var isSaving = false
  var isTurnRunning = false
  /// `true` when another compose box is on the screen. Then only the one with the keyboard takes
  /// Command-Return.
  var needsFocusForShortcuts = false
  var showsQuickPrompts = false
  var siblingAgents: [SiblingAgent] = []
  var contextualStrings: [String] = []
  /// Goes up when the owner wants to edit the text. A dictation finishes first, and does not send.
  var editDraftTrigger = 0
  var autoDictateTrigger = 0
  /// See `SendTarget`.
  var requestChanges: () -> Int = { 0 }
  /// Why an image did not come into the box. The view above the box shows it.
  var imageNotice: Binding<ImageNotice?> = .constant(nil)
  let onSend: (PromptContent, ComposeMeaning, PromptMode) -> Bool
  var onOpenImage: (ChatImage) -> Void = { _ in }
  var onSelectSibling: ((AgentID) -> Void)? = nil
  /// `nil` while the quick prompts are not allowed.
  var onToggleQuickPrompts: (() -> Void)? = nil
  /// `nil` while the skills are not allowed, or when there are none.
  var onOpenSkills: (() -> Void)? = nil
  var onGestureFeedback: ((ComposeGestureFeedback?) -> Void)? = nil

  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @FocusState private var isFocused: Bool
  @State private var armedMeaning: ComposeMeaning?
  @State private var sendTaps = 0
  @State private var imageScreen: ImageSourceScreen?

  private var draft: ChatDraft { dictation.draft }
  private var dictator: SpeechDictator { dictation.dictator }

  private var target: SendTarget {
    SendTarget(
      meaning: meaning, canSend: canSend, requestChanges: requestChanges, submit: submit)
  }

  private var hasContent: Bool {
    draft.hasText || (draft.hasAttachments && meaning.takesAttachments)
  }

  private var canTapSend: Bool {
    canSend && hasContent && armedMeaning == meaning && dictation.canTakeSend(as: meaning)
  }

  var body: some View {
    let isHolding = dictation.isHolding
    // An edit always shows its button. It cannot be empty, so the button is off then.
    let showsSend = (hasContent || meaning == .edit) && !isHolding
    let canTapSend = canTapSend
    // One row while there is nothing to read or write, else the buttons under the text.
    let isExpanded =
      !dictator.isActive && (isFocused || draft.hasText || draft.hasAttachments || meaning == .edit)
    let layout =
      isExpanded
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
      : AnyLayout(HStackLayout(spacing: 8))
    VStack(spacing: 8) {
      if !draft.files.isEmpty {
        DraftFileStrip(
          files: draft.files, canGoOut: meaning.takesAttachments,
          onRemove: { file in
            dictation.stopWaiting()
            draft.remove(file)
          }
        )
        .transition(.opacity)
      }
      if !draft.images.isEmpty {
        DraftImageStrip(
          draft: draft, canGoOut: meaning.takesAttachments,
          isWaitingToSend: dictation.isWaitingForImages,
          onOpen: onOpenImage,
          onRemove: { image in
            dictation.stopWaiting()
            draft.remove(image)
          },
          onStopWaiting: dictation.stopWaiting
        )
        .transition(.opacity)
      }
      layout {
        // The image button is next to the text and not with the other tools, because a small iPhone
        // has no space for it there.
        HStack(alignment: .bottom, spacing: 8) {
          field
          if !dictator.isActive, meaning.takesAttachments {
            ImageMenu(onOpen: { imageScreen = $0 }, onPaste: addImages)
              .transition(buttonTransition)
          }
        }
        HStack(spacing: 8) {
          if !dictator.isActive {
            tools
          }
          if isExpanded {
            Spacer(minLength: 0)
          }
          if dictator.isActive, !isHolding {
            Button("Cancel dictation", systemImage: "xmark", action: dictation.cancel)
              .buttonStyle(ComposeButtonStyle())
              .transition(buttonTransition)
            if dictator.isListening {
              Button("Stop dictation", systemImage: "stop.fill", action: dictation.stop)
                .buttonStyle(ComposeButtonStyle(look: showsSend ? .plain : .recording))
                .transition(buttonTransition)
            }
          } else if draft.hasText, !isHolding {
            Button("Dictate more", systemImage: "mic.fill", action: startDictation)
              .buttonStyle(ComposeButtonStyle())
              .transition(buttonTransition)
          } else {
            WalkieMicButton(
              isHolding: $dictation.isHolding,
              isProminent: !showsSend,
              sendsOnRelease: meaning == .prompt,
              onTapDictate: startDictation,
              onBeginHold: {
                isFocused = false
                dictation.beginHold(for: target, contextualStrings: contextualStrings)
              },
              onLockHandsFree: dictation.lockHold,
              onCancelHold: dictation.cancel,
              onRelease: { dictation.releaseHold(for: target) }
            )
            .transition(buttonTransition)
          }
          if showsSend, !meaning.isDenyReason {
            SendButton(meaning: meaning, isTurnRunning: isTurnRunning, onSend: send)
              .disabled(!canTapSend || meaning.isBlocked)
              // A press that began before the request came or went ends without an action.
              .id(meaning.requestID)
              .transition(buttonTransition)
          }
        }
      }
      if showsSend, meaning.isDenyReason {
        DenyWithReasonButton { send(.steer) }
          .disabled(!canTapSend)
          .id(meaning.requestID)
          .transition(buttonTransition)
      }
    }
    .padding(.horizontal, 10)
    .padding(.vertical, 8)
    .background { ComposeFrame(isFocused: isFocused, isListening: dictator.isListening) }
    .background {
      SendShortcuts(canQueue: isTurnRunning && meaning == .prompt, onSend: send)
        .disabled(
          !showsSend || !canTapSend || meaning.isBlocked || (needsFocusForShortcuts && !isFocused))
    }
    .modifier(
      ImageInputs(
        screen: $imageScreen, notice: imageNotice, freePlaces: draft.freeImagePlaces,
        canDrop: meaning.takesAttachments && !isSaving && !dictator.isActive, onAdd: addImages)
    )
    .disabled(isSaving)
    .arm($armedMeaning, for: meaning)
    .animation(.spring(duration: 0.2, bounce: 0), value: isExpanded)
    .animation(.spring(duration: 0.2, bounce: 0), value: isFocused)
    .animation(.spring(duration: 0.2, bounce: 0), value: dictator.isListening)
    .animation(.spring(duration: 0.2, bounce: 0), value: dictator.isActive)
    .animation(.spring(duration: 0.2, bounce: 0), value: isHolding)
    .animation(.spring(duration: 0.2, bounce: 0), value: draft.hasText)
    .animation(.spring(duration: 0.2, bounce: 0), value: draft.images.count)
    .animation(.spring(duration: 0.2, bounce: 0), value: draft.files.count)
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    .dictationEvents(of: dictation, target: target)
    .onChange(of: isFocused) { _, focused in
      if focused { dictation.fieldDidGetFocus() }
    }
    .onChange(of: dictation.focusRequests) { focusField() }
    .onChange(of: editDraftTrigger) { dictation.edit() }
    .onChange(of: autoDictateTrigger, initial: true) { _, newValue in
      guard newValue > 0, !dictator.isActive else { return }
      startDictation()
    }
    .onDisappear { dictation.screenDidDisappear() }
    .sensoryFeedback(.impact(weight: .medium), trigger: sendTaps)
  }

  private var field: some View {
    ZStack(alignment: .leading) {
      if dictator.isActive {
        DictationStatus(dictator: dictator, text: dictation.statusText(for: target))
          .transition(
            reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.85)))
      } else {
        TextField(
          "Prompt", text: Bindable(draft).typed,
          prompt: Text(meaning.placeholder(isTurnRunning: isTurnRunning))
            .foregroundStyle(Theme.muted),
          axis: .vertical
        )
        .foregroundStyle(Theme.text)
        .lineLimit(isFocused ? 1...5 : 1...1)
        .textInputAutocapitalization(.never)
        .focused($isFocused)
      }
    }
    .padding(.horizontal, 6)
    .padding(.vertical, 4)
    .frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
    .contentShape(.rect)
    .modifier(
      ComposePillGestures(
        isInteractive: !dictator.isActive && !isFocused,
        siblingAgents: siblingAgents,
        onSelectSibling: onSelectSibling,
        onPullQuickPrompts: onToggleQuickPrompts,
        onPullSkills: openSkills,
        onGestureFeedback: onGestureFeedback)
    )
  }

  @ViewBuilder private var tools: some View {
    if let openSkills {
      Button(action: openSkills) {
        Text(verbatim: "/")
          .font(.body.monospaced().weight(.semibold))
      }
      .buttonStyle(ComposeButtonStyle())
      .accessibilityLabel("Skills")
      .transition(buttonTransition)
    }
    if let onToggleQuickPrompts {
      Button("Quick prompts", systemImage: "bolt.fill", action: onToggleQuickPrompts)
        .buttonStyle(ComposeButtonStyle(look: showsQuickPrompts ? .selected : .plain))
        .accessibilityAddTraits(showsQuickPrompts ? .isSelected : [])
        .transition(buttonTransition)
    }
    if isFocused {
      Button("Hide keyboard", systemImage: "keyboard.chevron.compact.down") { isFocused = false }
        .buttonStyle(ComposeButtonStyle())
        .transition(buttonTransition)
    }
  }

  private var openSkills: (() -> Void)? {
    onOpenSkills.map { open in
      {
        // A chosen skill changes the text.
        dictation.stopWaiting()
        open()
      }
    }
  }

  private var buttonTransition: AnyTransition {
    reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.9))
  }

  private func startDictation() {
    isFocused = false
    dictation.start(contextualStrings: contextualStrings)
  }

  private func focusField() {
    // The text field must be on the screen first. It comes back when the dictation ends.
    Task {
      await Task.yield()
      isFocused = true
    }
  }

  private func addImages(_ loads: [ImageLoad]) {
    guard !loads.isEmpty else { return }
    dictation.stopWaiting()
    imageNotice.wrappedValue = draft.addImages(loads) ? nil : .tooMany
  }

  // MARK: - Send

  /// The action of the send buttons.
  private func send(_ mode: PromptMode) {
    guard canTapSend else { return }
    dictation.send(mode, to: target)
  }

  private func submit(as meaning: ComposeMeaning, mode: PromptMode) -> Bool {
    var content = PromptContent(text: draft.trimmedText)
    if meaning.takesAttachments {
      guard let images = draft.readyImages else { return false }
      content.images = images
      content.files = draft.files
    }
    // The first of two fast taps clears the draft, so the second one sends nothing.
    guard !content.isBlank, onSend(content, meaning, mode) else { return false }
    sendTaps += 1
    // An edit stays in the box until the Mac has it.
    if meaning != .edit {
      draft.clearText()
      if meaning.takesAttachments { draft.removeAttachments() }
    }
    isFocused = false
    return true
  }
}

extension ComposeMeaning {
  fileprivate var isDenyReason: Bool {
    if case .denyReason = self { return true }
    return false
  }

  fileprivate var isBlocked: Bool {
    if case .blocked = self { return true }
    return false
  }
}

/// The border of a box in which the owner writes or speaks.
struct ComposeFrame: View {
  let isFocused: Bool
  let isListening: Bool

  var body: some View {
    let color = isListening ? Theme.failure : isFocused ? Theme.accent : Theme.border
    RoundedRectangle(cornerRadius: 16)
      .fill(Theme.panel)
      .strokeBorder(color, lineWidth: isFocused || isListening ? 1.5 : 1)
      .background {
        if isFocused || isListening {
          RoundedRectangle(cornerRadius: 19)
            .fill(color.opacity(0.25))
            .padding(-3)
        }
      }
  }
}

#if DEBUG
  #Preview("Idle (voice-first)") {
    ComposeBox(
      dictation: DictationController(draft: ChatDraft()), canSend: true,
      onSend: { _, _, _ in true }, onToggleQuickPrompts: {}, onOpenSkills: {}
    )
    .padding()
  }

  #Preview("Listening") {
    ComposeBox(
      dictation: DictationController(
        draft: ChatDraft("Run the tests and check why the build failed"),
        dictator: SpeechDictator(previewState: .listening, audioLevel: 0.65)),
      canSend: true,
      onSend: { _, _, _ in true }
    )
    .padding()
  }

  #Preview("Draft ready") {
    ComposeBox(
      dictation: DictationController(
        draft: ChatDraft("Refactor the parser to handle empty lines")),
      canSend: true, onSend: { _, _, _ in true }, onToggleQuickPrompts: {}, onOpenSkills: {}
    )
    .padding()
  }
#endif
