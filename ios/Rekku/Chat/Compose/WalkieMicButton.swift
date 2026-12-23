import SwiftUI

/// Voice button supporting both quick-tap hands-free dictation and press-and-hold walkie-talkie
/// recording (slide up to lock hands-free, slide left to cancel, release to finish).
struct WalkieMicButton: View {
  /// `true` while a hold records. The owner of the binding sets it to `false` when the dictation
  /// ends before the finger is up.
  @Binding var isHolding: Bool
  /// `false` next to a send button, which is then the main one.
  let isProminent: Bool
  /// `false` while a request is open. Then the text of a hold stays in the box.
  let sendsOnRelease: Bool
  let onTapDictate: () -> Void
  let onBeginHold: () -> Void
  let onLockHandsFree: () -> Void
  let onCancelHold: () -> Void
  let onRelease: () -> Void

  private enum Press {
    case idle
    case pressing
    case held
    /// The finger of a hold is up. The action of the button can come after that, and must not
    /// count as a tap. The next touch starts a new press.
    case holdEnded
  }

  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @State private var press = Press.idle
  /// SwiftUI resets it also when the system cancels the touch. `onEnded` does not run then.
  @GestureState private var isTouching = false
  @State private var isLockArmed = false
  @State private var isCancelArmed = false
  @State private var armDetentCount = 0
  @State private var holdTask: Task<Void, Never>?

  var body: some View {
    Button(action: tap) {
      Image(systemName: isCancelArmed ? "xmark" : "mic.fill")
    }
    .buttonStyle(
      ComposeButtonStyle(look: isHolding ? .recording : isProminent ? .prominent : .plain)
    )
    .accessibilityLabel("Dictate")
    .accessibilityHint(
      sendsOnRelease
        ? "Tap for hands-free dictation, or hold to speak and release to send."
        : "Tap for hands-free dictation, or hold to speak. The text stays in the box."
    )
    // VoiceOver starts no press, so `tap` could ignore it after a hold.
    .accessibilityAction { onTapDictate() }
    .scaleEffect(isHolding && !reduceMotion ? 1.12 : 1.0)
    .animation(.spring(duration: 0.2, bounce: 0.15), value: isHolding)
    .overlay(alignment: .top) {
      if isHolding {
        WalkieLockHint(isArmed: isLockArmed)
          .transition(.opacity.combined(with: .offset(y: 8)))
      }
    }
    .overlay(alignment: .leading) {
      if isHolding {
        WalkieCancelHint(isArmed: isCancelArmed)
          .transition(.opacity)
      }
    }
    .simultaneousGesture(
      // Global, because the button can move under the finger when the compose box changes its height.
      DragGesture(minimumDistance: 0, coordinateSpace: .global)
        .updating($isTouching) { _, isTouching, _ in isTouching = true }
        .onChanged { value in
          if press == .idle || press == .holdEnded { beginPress() }
          guard press == .held, isHolding else { return }
          updateArming(value.translation)
        }
        .onEnded { _ in endPress(isCancelled: false) }
    )
    .onChange(of: isTouching) { _, isTouching in
      // After a normal end, `onEnded` has already ended the press.
      if !isTouching { endPress(isCancelled: true) }
    }
    .onChange(of: isHolding) { _, holding in
      if !holding { disarm() }
    }
    .onDisappear {
      holdTask?.cancel()
      press = .idle
      disarm()
    }
    .animation(.spring(duration: 0.2, bounce: 0), value: isLockArmed)
    .animation(.spring(duration: 0.2, bounce: 0), value: isCancelArmed)
    .sensoryFeedback(.impact(flexibility: .soft), trigger: armDetentCount)
  }

  private func tap() {
    guard press == .idle || press == .pressing else { return }
    holdTask?.cancel()
    press = .idle
    onTapDictate()
  }

  private func beginPress() {
    press = .pressing
    holdTask?.cancel()
    holdTask = Task {
      try? await Task.sleep(for: .milliseconds(200))
      guard !Task.isCancelled, press == .pressing else { return }
      press = .held
      onBeginHold()
    }
  }

  /// Does nothing when the press has already ended.
  private func endPress(isCancelled: Bool) {
    holdTask?.cancel()
    switch press {
    case .idle, .holdEnded:
      return
    case .pressing:
      press = .idle
    case .held:
      press = .holdEnded
      let isLocked = isLockArmed
      let cancels = isCancelled || isCancelArmed
      disarm()
      guard isHolding else { return }
      if cancels {
        onCancelHold()
      } else if isLocked {
        onLockHandsFree()
      } else {
        onRelease()
      }
    }
  }

  private func updateArming(_ translation: CGSize) {
    let dx = translation.width
    let dy = translation.height
    let nextLock = dy < -46 && abs(dy) > abs(dx)
    let nextCancel = dx < -54 && abs(dx) > abs(dy)
    if nextLock != isLockArmed {
      isLockArmed = nextLock
      if nextLock { armDetentCount += 1 }
    }
    if nextCancel != isCancelArmed {
      isCancelArmed = nextCancel
      if nextCancel { armDetentCount += 1 }
    }
  }

  private func disarm() {
    isLockArmed = false
    isCancelArmed = false
  }
}

private struct WalkieLockHint: View {
  let isArmed: Bool

  var body: some View {
    VStack(spacing: 3) {
      Image(systemName: isArmed ? "lock.fill" : "lock.open")
        .font(.footnote.weight(.semibold))
      Text("Lock")
        .font(.caption2.weight(.semibold))
    }
    .foregroundStyle(isArmed ? Theme.accent : Theme.muted)
    .padding(.horizontal, 9)
    .padding(.vertical, 8)
    .floatingCard(border: isArmed ? Theme.accent : Theme.border)
    .offset(y: isArmed ? -72 : -64)
    .scaleEffect(isArmed ? 1.08 : 1.0)
    .allowsHitTesting(false)
  }
}

private struct WalkieCancelHint: View {
  let isArmed: Bool

  var body: some View {
    Label("Cancel", systemImage: "chevron.left")
      .font(.caption.weight(.semibold))
      .foregroundStyle(isArmed ? Theme.failure : Theme.muted)
      .padding(.horizontal, 10)
      .padding(.vertical, 6)
      .floatingCard(border: isArmed ? Theme.failure : Theme.border)
      .fixedSize()
      .offset(x: -92)
      .allowsHitTesting(false)
  }
}
