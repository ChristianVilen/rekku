import RekkuProtocol
import SwiftUI

/// A voice-first text box for the agent. When empty, the primary button starts dictation without
/// opening the software keyboard. Return makes a new line. The send button and Command-Return send.
///
/// `onSend` gets the content with what the tapped button said. When it takes the content, the box
/// clears and hides the keyboard. When it returns `false`, the content stays.
struct ComposeBox: View {
  @Bindable var draft: ChatDraft
  let dictator: SpeechDictator
  let canSend: Bool
  var meaning = ComposeMeaning.prompt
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
  /// A number that changes with the open requests. A closure, because a send after dictation needs
  /// the value of that moment and not the one of the last redraw.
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
  @State private var afterDictation = AfterDictation.keepText
  @State private var listenStartTaps = 0
  @State private var listenStopTaps = 0
  @State private var sendTaps = 0
  @State private var lockConfirmTaps = 0
  @State private var isWalkieHolding = false
  /// `requestChanges` at the start of the hold. `nil` when a request was open then.
  @State private var changesAtHoldStart: Int?
  @State private var waitingSend: WaitingSend?
  @State private var imageScreen: ImageSourceScreen?

  /// What happens when the last words of a dictation are in the draft.
  private enum AfterDictation {
    case keepText
    case edit
    /// `requestChanges` is the number at the tap or release. When it is different at the end, a
    /// request came or went in the meantime, and the text stays. A hold without a word must not send
    /// images that the owner only prepared, so it has `needsText`.
    case send(as: ComposeMeaning, mode: PromptMode, requestChanges: Int, needsText: Bool)
  }

  /// A dictated prompt that goes out by itself when its images are ready.
  private struct WaitingSend: Equatable {
    let id = UUID()
    let mode: PromptMode
    let requestChanges: Int
  }

  /// What the waiting prompt looks at.
  private struct SendCondition: Equatable {
    let meaning: ComposeMeaning
    let canSend: Bool
    let hasReadyImages: Bool
    let hasFailedImage: Bool
  }

  /// As long as the outbox tries to send an action.
  private static let longestWait: Duration = .seconds(60)

  var body: some View {
    let hasImages = !draft.images.isEmpty
    let showsSend =
      (draft.hasText || (hasImages && meaning == .prompt)) && !isWalkieHolding
    let canTapSend =
      canSend && armedMeaning == meaning && !dictator.isFinishing && imagesAllowSend
    // One row while there is nothing to read or write, else the buttons under the text.
    let isExpanded = !dictator.isActive && (isFocused || draft.hasText || hasImages)
    let layout =
      isExpanded
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
      : AnyLayout(HStackLayout(spacing: 8))
    VStack(spacing: 8) {
      if hasImages {
        DraftImageStrip(
          draft: draft, canGoOut: meaning == .prompt, isWaitingToSend: waitingSend != nil,
          onOpen: onOpenImage,
          onRemove: { image in
            waitingSend = nil
            draft.remove(image)
          },
          onStopWaiting: { waitingSend = nil }
        )
        .transition(.opacity)
      }
      layout {
        // The image button is next to the text and not with the other tools, because a small iPhone
        // has no space for it there.
        HStack(alignment: .bottom, spacing: 8) {
          field
          if !dictator.isActive, meaning == .prompt {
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
          if dictator.isActive, !isWalkieHolding {
            Button("Cancel dictation", systemImage: "xmark", action: cancelDictation)
              .buttonStyle(ComposeButtonStyle())
              .transition(buttonTransition)
            if dictator.isListening {
              Button("Stop dictation", systemImage: "stop.fill") {
                finishDictation(then: .keepText)
              }
              .buttonStyle(ComposeButtonStyle(look: showsSend ? .plain : .recording))
              .transition(buttonTransition)
            }
          } else if draft.hasText, !isWalkieHolding {
            Button("Dictate more", systemImage: "mic.fill", action: startDictation)
              .buttonStyle(ComposeButtonStyle())
              .transition(buttonTransition)
          } else {
            WalkieMicButton(
              isHolding: $isWalkieHolding,
              isProminent: !showsSend,
              sendsOnRelease: meaning == .prompt,
              onTapDictate: startDictation,
              onBeginHold: startWalkieDictation,
              onLockHandsFree: lockWalkieToHandsFree,
              onCancelHold: cancelWalkieDictation,
              onRelease: releaseWalkie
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
        canDrop: meaning == .prompt && !dictator.isActive, onAdd: addImages)
    )
    .arm($armedMeaning, for: meaning)
    .animation(.spring(duration: 0.2, bounce: 0), value: isExpanded)
    .animation(.spring(duration: 0.2, bounce: 0), value: isFocused)
    .animation(.spring(duration: 0.2, bounce: 0), value: dictator.isListening)
    .animation(.spring(duration: 0.2, bounce: 0), value: dictator.isActive)
    .animation(.spring(duration: 0.2, bounce: 0), value: isWalkieHolding)
    .animation(.spring(duration: 0.2, bounce: 0), value: draft.hasText)
    .animation(.spring(duration: 0.2, bounce: 0), value: draft.images.count)
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    .onChange(
      of: SendCondition(
        meaning: meaning, canSend: canSend, hasReadyImages: draft.readyImages != nil,
        hasFailedImage: draft.hasFailedImage)
    ) { sendWaitingPrompt() }
    .task(id: waitingSend?.id) {
      guard waitingSend != nil else { return }
      try? await Task.sleep(for: Self.longestWait)
      if !Task.isCancelled { waitingSend = nil }
    }
    .onChange(of: isFocused) { _, focused in
      // The owner wants to change the text.
      if focused { waitingSend = nil }
      if focused, dictator.isActive {
        isWalkieHolding = false
        afterDictation = .keepText
        dictator.finish()
      }
    }
    .onChange(of: dictator.isListening) { _, isListening in
      // The dictation can end during a hold, for example with a phone call.
      if !isListening { isWalkieHolding = false }
    }
    .onChange(of: dictator.isActive) { _, isActive in
      if !isActive { dictationDidEnd() }
    }
    .onChange(of: editDraftTrigger) { _, _ in
      if dictator.isActive {
        isWalkieHolding = false
        finishDictation(then: .edit)
      } else {
        focusField()
      }
    }
    .onChange(of: autoDictateTrigger, initial: true) { _, newValue in
      guard newValue > 0, !dictator.isActive else { return }
      startDictation()
    }
    .onDisappear {
      waitingSend = nil
      isWalkieHolding = false
      afterDictation = .keepText
      dictator.finish()
    }
    .sensoryFeedback(.impact(weight: .medium), trigger: listenStartTaps)
    .sensoryFeedback(.impact(weight: .light), trigger: listenStopTaps)
    .sensoryFeedback(.impact(weight: .medium), trigger: sendTaps)
    .sensoryFeedback(.impact(weight: .medium), trigger: lockConfirmTaps)
  }

  private var field: some View {
    ZStack(alignment: .leading) {
      if dictator.isActive {
        DictationStatus(dictator: dictator, text: dictationStatus)
          .transition(
            reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.85)))
      } else {
        TextField(
          "Prompt", text: $draft.typed,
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
        waitingSend = nil
        open()
      }
    }
  }

  private var buttonTransition: AnyTransition {
    reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.9))
  }

  private var dictationStatus: LocalizedStringKey {
    guard isWalkieHolding, dictator.state == .listening else {
      return dictator.statusText
    }
    return sendsOnRelease ? "Release to send…" : "Release to keep…"
  }

  // MARK: - Dictation

  private func startDictation() {
    isFocused = false
    waitingSend = nil
    afterDictation = .keepText
    listenStartTaps += 1
    dictator.start(into: draft, contextualStrings: contextualStrings)
  }

  private func startWalkieDictation() {
    isWalkieHolding = true
    changesAtHoldStart = meaning == .prompt ? requestChanges() : nil
    startDictation()
  }

  /// `true` when no request was open at any time during the hold. With a request, the release must
  /// not send: the owner did not tap a button that says "Deny" or "Answer".
  private var sendsOnRelease: Bool {
    meaning == .prompt && changesAtHoldStart == requestChanges() && imagesCanBecomeReady
  }

  private func lockWalkieToHandsFree() {
    isWalkieHolding = false
    lockConfirmTaps += 1
  }

  private func cancelWalkieDictation() {
    isWalkieHolding = false
    cancelDictation()
  }

  private func releaseWalkie() {
    isWalkieHolding = false
    if canSend, sendsOnRelease {
      finishDictation(
        then: .send(
          as: .prompt, mode: .steer, requestChanges: requestChanges(), needsText: true))
    } else {
      finishDictation(then: .keepText)
    }
  }

  private func finishDictation(then next: AfterDictation) {
    listenStopTaps += 1
    afterDictation = next
    dictator.finish()
  }

  private func cancelDictation() {
    listenStopTaps += 1
    afterDictation = .keepText
    dictator.cancel()
  }

  private func dictationDidEnd() {
    let next = afterDictation
    afterDictation = .keepText
    switch next {
    case .keepText:
      break
    case .edit:
      focusField()
    case .send(let tapped, let mode, let changes, let needsText):
      // After an error, the text can miss its end.
      guard dictator.state == .idle, canSend, meaning == tapped, requestChanges() == changes,
        draft.hasText || !needsText
      else { return }
      if tapped == .prompt, draft.readyImages == nil, imagesCanBecomeReady {
        waitingSend = WaitingSend(mode: mode, requestChanges: changes)
      } else {
        submit(as: tapped, mode: mode)
      }
    }
  }

  private func focusField() {
    // The text field must be on the screen first. It comes back when the dictation ends.
    Task {
      await Task.yield()
      isFocused = true
    }
  }

  // MARK: - Images

  /// `false` when an image failed or there are too many. Only the owner can change that.
  private var imagesCanBecomeReady: Bool {
    !draft.hasFailedImage && draft.surplusImages == 0
  }

  /// After a dictation, the prompt waits for its images by itself.
  private var imagesAllowSend: Bool {
    meaning != .prompt || draft.readyImages != nil
      || (dictator.isActive && imagesCanBecomeReady)
  }

  private func addImages(_ loads: [ImageLoad]) {
    guard !loads.isEmpty else { return }
    waitingSend = nil
    imageNotice.wrappedValue = draft.addImages(loads) ? nil : .tooMany
  }

  // MARK: - Send

  /// The action of the send buttons.
  private func send(_ mode: PromptMode) {
    guard canSend, armedMeaning == meaning, !dictator.isFinishing, imagesAllowSend else { return }
    if dictator.isActive {
      finishDictation(
        then: .send(
          as: meaning, mode: mode, requestChanges: requestChanges(), needsText: false))
    } else {
      submit(as: meaning, mode: mode)
    }
  }

  private func submit(as meaning: ComposeMeaning, mode: PromptMode) {
    var content = PromptContent(text: draft.trimmedText)
    if meaning == .prompt {
      guard let images = draft.readyImages else { return }
      content.images = images
    }
    // The first of two fast taps clears the draft, so the second one sends nothing.
    guard !content.isEmpty, onSend(content, meaning, mode) else { return }
    waitingSend = nil
    sendTaps += 1
    draft.clearText()
    if meaning == .prompt { draft.removeAllImages() }
    isFocused = false
  }

  /// Sends the waiting prompt when its images are ready. A request that came or went, or an image
  /// that failed, ends the wait. Then the text and the images stay in the box.
  private func sendWaitingPrompt() {
    guard let waiting = waitingSend else { return }
    guard meaning == .prompt, requestChanges() == waiting.requestChanges, imagesCanBecomeReady
    else {
      waitingSend = nil
      return
    }
    guard canSend, draft.readyImages != nil else { return }
    submit(as: .prompt, mode: waiting.mode)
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
      draft: ChatDraft(), dictator: SpeechDictator(), canSend: true, onSend: { _, _, _ in true },
      onToggleQuickPrompts: {}, onOpenSkills: {}
    )
    .padding()
  }

  #Preview("Listening") {
    ComposeBox(
      draft: ChatDraft("Run the tests and check why the build failed"),
      dictator: SpeechDictator(previewState: .listening, audioLevel: 0.65),
      canSend: true,
      onSend: { _, _, _ in true }
    )
    .padding()
  }

  #Preview("Draft ready") {
    ComposeBox(
      draft: ChatDraft("Refactor the parser to handle empty lines"),
      dictator: SpeechDictator(), canSend: true, onSend: { _, _, _ in true },
      onToggleQuickPrompts: {}, onOpenSkills: {}
    )
    .padding()
  }
#endif
