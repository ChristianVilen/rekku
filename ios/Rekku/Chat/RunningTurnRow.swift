import SwiftUI

/// The line above the compose box while a turn runs: its time and **Stop**.
struct RunningTurnRow: View {
  let since: Date?
  /// `true` while a request is open.
  let isWaiting: Bool
  let canStop: Bool
  let onStop: () -> Void

  @ScaledMetric(relativeTo: .subheadline) private var ringSize = 13.0

  var body: some View {
    HStack(spacing: 9) {
      if isWaiting {
        Text("Waits for you")
      } else {
        WorkingRing()
          .frame(width: ringSize, height: ringSize)
        if let since {
          Text("Working, \(Text(since, style: .timer).monospacedDigit())")
        } else {
          Text("Working")
        }
      }
      Spacer()
      Button(role: .destructive, action: onStop) {
        Text("Stop")
          .fontWeight(.semibold)
          .foregroundStyle(Theme.failure)
          .padding(.horizontal, 16)
          .frame(minHeight: 32)
          .overlay {
            RoundedRectangle(cornerRadius: 10)
              .strokeBorder(Theme.failure.opacity(0.5), lineWidth: 1)
          }
          .padding(.vertical, 6)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .disabled(!canStop)
      .opacity(canStop ? 1 : 0.4)
      .accessibilityHint("Stops the running turn")
    }
    .font(.subheadline)
    .foregroundStyle(Theme.muted)
    .padding(.horizontal, 6)
  }
}

/// A small card that shows while the socket reconnects.
struct ReconnectingNotice: View {
  let isConnecting: Bool

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack {
      if isConnecting {
        HStack(spacing: 8) {
          ProgressView()
            .controlSize(.small)
          Text("Reconnecting…")
            .font(.footnote.weight(.medium))
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .floatingCard()
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
        .padding(.bottom, 8)
        .transition(
          reduceMotion
            ? .opacity
            : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .allowsHitTesting(false)
    .animation(.spring(duration: 0.22, bounce: 0), value: isConnecting)
  }
}
