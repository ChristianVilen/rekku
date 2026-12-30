import RekkuProtocol
import SwiftUI

/// The send button next to the text. For a reason to deny, there is `DenyWithReasonButton`.
struct SendButton: View {
  let meaning: ComposeMeaning
  let isTurnRunning: Bool
  let onSend: (PromptMode) -> Void

  var body: some View {
    Group {
      switch meaning {
      case .prompt where isTurnRunning:
        SteerButton(onSend: onSend)
      case .prompt, .blocked, .denyReason:
        Button {
          onSend(.steer)
        } label: {
          SendLabel(title: "Send")
        }
        .accessibilityLabel("Send prompt")
      case .edit:
        Button {
          onSend(.steer)
        } label: {
          Text("Save")
            .fixedSize()
        }
        .accessibilityLabel("Save the queued prompt")
      case .ownAnswer:
        Button {
          onSend(.steer)
        } label: {
          SendLabel(title: "Answer")
        }
        .accessibilityLabel("Answer in your own words")
      }
    }
    .buttonStyle(ComposeButtonStyle(look: .prominent))
  }
}

private struct SendLabel: View {
  let title: LocalizedStringKey

  var body: some View {
    HStack(spacing: 5) {
      Text(title)
      Image(systemName: "arrow.up")
        .imageScale(.small)
    }
    .fixedSize()
  }
}

/// While a turn runs, a tap steers and a long press offers the queue.
private struct SteerButton: View {
  let onSend: (PromptMode) -> Void

  var body: some View {
    Menu {
      Button {
        onSend(.steer)
      } label: {
        Label("Send now", systemImage: "arrow.up")
        Text("The agent reads it during this turn")
      }
      Button {
        onSend(.queue)
      } label: {
        Label("Queue", systemImage: "clock")
        Text("The agent gets it when this turn ends")
      }
    } label: {
      SendLabel(title: "Send")
    } primaryAction: {
      onSend(.steer)
    }
    .menuStyle(.button)
    .menuOrder(.fixed)
    .accessibilityLabel("Send now")
    .accessibilityHint("The agent reads it during this turn")
    .accessibilityAction(named: "Queue") { onSend(.queue) }
  }
}

/// The wide button under the text while an approval is open. It appears where the owner could tap
/// something else a moment ago, so it is off for its first half second.
struct DenyWithReasonButton: View {
  let action: () -> Void

  @State private var armedKey: Bool?

  var body: some View {
    Button("Deny with reason", action: action)
      .buttonStyle(CardButtonStyle(look: .destructiveProminent))
      .disabled(armedKey != true)
      .arm($armedKey, for: true)
  }
}

/// Command-Return sends, and Option-Return queues while a turn runs. These are not on the visible
/// buttons, because a menu takes no shortcut for its main action.
struct SendShortcuts: View {
  let canQueue: Bool
  let onSend: (PromptMode) -> Void

  var body: some View {
    ZStack {
      Button("Send") { onSend(.steer) }
        .keyboardShortcut(.return, modifiers: .command)
      if canQueue {
        Button("Queue") { onSend(.queue) }
          .keyboardShortcut(.return, modifiers: .option)
      }
    }
    .frame(width: 0, height: 0)
    .opacity(0)
    .allowsHitTesting(false)
    .accessibilityHidden(true)
  }
}
