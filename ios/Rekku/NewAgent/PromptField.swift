import RekkuProtocol
import SwiftUI

/// A text field for a long prompt, with dictation and images. Unlike `ComposeBox`, it sends nothing:
/// the screen around it has the button for that.
struct PromptField: View {
  @Bindable var dictation: DictationController
  let contextualStrings: [String]
  let onOpenImage: (ChatImage) -> Void

  @FocusState private var isFocused: Bool
  @Environment(\.isEnabled) private var isEnabled
  @State private var imageNotice: ImageNotice?
  @State private var imageScreen: ImageSourceScreen?

  private var draft: ChatDraft { dictation.draft }
  private var dictator: SpeechDictator { dictation.dictator }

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
      if focused { dictation.fieldDidGetFocus() }
    }
    .onChange(of: dictation.focusRequests) {
      // The text field must be on the screen first.
      Task {
        await Task.yield()
        isFocused = true
      }
    }
  }

  @ViewBuilder private var text: some View {
    if dictator.isActive {
      Button(action: dictation.edit) {
        Text(verbatim: draft.hasText ? draft.text : " ")
          .multilineTextAlignment(.leading)
          .frame(maxWidth: .infinity, minHeight: 96, alignment: .topLeading)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .accessibilityHint("Stops the dictation, so that you can edit the text")
    } else {
      TextField(
        "First prompt", text: Bindable(draft).typed,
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
        DictationStatus(dictator: dictator, text: dictation.statusText(for: nil))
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
      if dictator.isActive, !dictation.isHolding {
        Button("Cancel dictation", systemImage: "xmark", action: dictation.cancel)
          .buttonStyle(ComposeButtonStyle())
        if dictator.isListening {
          Button("Stop dictation", systemImage: "stop.fill", action: dictation.stop)
            .buttonStyle(ComposeButtonStyle(look: .recording))
        }
      } else {
        WalkieMicButton(
          isHolding: $dictation.isHolding, isProminent: !draft.hasText, sendsOnRelease: false,
          onTapDictate: {
            isFocused = false
            dictation.start(contextualStrings: contextualStrings)
          },
          onBeginHold: {
            isFocused = false
            dictation.beginHold(for: nil, contextualStrings: contextualStrings)
          },
          onLockHandsFree: dictation.lockHold,
          onCancelHold: dictation.cancel,
          onRelease: { dictation.releaseHold(for: nil) })
      }
    }
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
  }

  private func addImages(_ loads: [ImageLoad]) {
    guard !loads.isEmpty else { return }
    imageNotice = draft.addImages(loads) ? nil : .tooMany
  }
}
