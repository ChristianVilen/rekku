import RekkuProtocol
import SwiftUI

/// A text field for a long prompt, with dictation and images. Unlike `ComposeBox`, it sends nothing:
/// the screen around it has the button for that.
struct PromptField: View {
  @Bindable var draft: ChatDraft
  let dictator: SpeechDictator
  let contextualStrings: [String]
  let onOpenImage: (ChatImage) -> Void

  @FocusState private var isFocused: Bool
  @Environment(\.isEnabled) private var isEnabled
  @State private var imageNotice: ImageNotice?
  @State private var imageScreen: ImageSourceScreen?
  @State private var isHolding = false
  @State private var editsAfterDictation = false
  @State private var listenTaps = 0

  var body: some View {
    VStack(spacing: 0) {
      DictationErrorOverlay(dictator: dictator)
      ImageNoticeOverlay(notice: $imageNotice)
      VStack(alignment: .leading, spacing: 8) {
        if !draft.images.isEmpty {
          DraftImageStrip(
            draft: draft, canGoOut: true, isWaitingToSend: false, onOpen: onOpenImage,
            onRemove: draft.remove, onStopWaiting: {})
        }
        text
          .padding(.horizontal, 6)
          .padding(.vertical, 4)
        buttons
      }
      .padding(.horizontal, 10)
      .padding(.vertical, 8)
      .background { ComposeFrame(isFocused: isFocused, isListening: dictator.isListening) }
    }
    .opacity(isEnabled ? 1 : 0.6)
    .modifier(
      ImageInputs(
        screen: $imageScreen, notice: $imageNotice, freePlaces: draft.freeImagePlaces,
        canDrop: isEnabled && !dictator.isActive, onAdd: addImages)
    )
    .animation(.spring(duration: 0.2, bounce: 0), value: dictator.isActive)
    .animation(.spring(duration: 0.2, bounce: 0), value: draft.images.count)
    .onChange(of: isFocused) { _, focused in
      if focused, dictator.isActive { finishDictation() }
    }
    .onChange(of: dictator.isListening) { _, isListening in
      // The dictation can end during a hold, for example with a phone call.
      if !isListening { isHolding = false }
    }
    .onChange(of: dictator.isActive) { _, isActive in
      guard !isActive, editsAfterDictation else { return }
      editsAfterDictation = false
      // The text field must be on the screen first.
      Task {
        await Task.yield()
        isFocused = true
      }
    }
    .sensoryFeedback(.impact(weight: .medium), trigger: listenTaps)
  }

  @ViewBuilder private var text: some View {
    if dictator.isActive {
      Button {
        editsAfterDictation = true
        finishDictation()
      } label: {
        Text(verbatim: draft.hasText ? draft.text : " ")
          .multilineTextAlignment(.leading)
          .frame(maxWidth: .infinity, minHeight: 96, alignment: .topLeading)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .accessibilityHint("Stops the dictation, so that you can edit the text")
    } else {
      TextField(
        "First prompt", text: $draft.typed,
        prompt: Text("What must the agent do?").foregroundStyle(Theme.muted), axis: .vertical
      )
      .foregroundStyle(Theme.text)
      .lineLimit(4...12)
      .textInputAutocapitalization(.never)
      .focused($isFocused)
      .frame(minHeight: 96, alignment: .topLeading)
      .contentShape(.rect)
      .onTapGesture { isFocused = true }
    }
  }

  private var buttons: some View {
    HStack(spacing: 8) {
      if dictator.isActive {
        DictationStatus(dictator: dictator, text: dictationStatus)
      } else {
        ImageMenu(onOpen: { imageScreen = $0 }, onPaste: addImages)
        if isFocused {
          Button("Hide keyboard", systemImage: "keyboard.chevron.compact.down") {
            isFocused = false
          }
          .buttonStyle(ComposeButtonStyle())
        }
        Spacer(minLength: 0)
      }
      if dictator.isActive, !isHolding {
        Button("Cancel dictation", systemImage: "xmark") { dictator.cancel() }
          .buttonStyle(ComposeButtonStyle())
        if dictator.isListening {
          Button("Stop dictation", systemImage: "stop.fill", action: finishDictation)
            .buttonStyle(ComposeButtonStyle(look: .recording))
        }
      } else {
        WalkieMicButton(
          isHolding: $isHolding, isProminent: !draft.hasText, sendsOnRelease: false,
          onTapDictate: startDictation,
          onBeginHold: {
            isHolding = true
            startDictation()
          },
          onLockHandsFree: { isHolding = false },
          onCancelHold: {
            isHolding = false
            dictator.cancel()
          },
          onRelease: finishDictation)
      }
    }
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
  }

  private var dictationStatus: LocalizedStringKey {
    isHolding && dictator.state == .listening ? "Release to keep…" : dictator.statusText
  }

  private func startDictation() {
    isFocused = false
    editsAfterDictation = false
    listenTaps += 1
    dictator.start(into: draft, contextualStrings: contextualStrings)
  }

  private func finishDictation() {
    isHolding = false
    listenTaps += 1
    dictator.finish()
  }

  private func addImages(_ loads: [ImageLoad]) {
    guard !loads.isEmpty else { return }
    imageNotice = draft.addImages(loads) ? nil : .tooMany
  }
}
