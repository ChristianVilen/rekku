import RekkuProtocol
import SwiftUI

/// The setup of the agent's new worktree, above the compose box.
struct SetupCard: View {
  let setup: Setup
  let outbox: ActionOutbox
  let canAct: Bool

  @State private var showsOutput = false

  var body: some View {
    let isStopped = setup.state == .stopped
    VStack(alignment: .leading, spacing: 4) {
      SetupStatus(setup: setup)
      SetupButtons(setup: setup, outbox: outbox, canAct: canAct) {
        if setup.output?.isEmpty == false {
          Button("Show output") { showsOutput = true }
        }
      }
      .padding(.horizontal, -10)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.horizontal, 14)
    .padding(.top, 12)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
    .overlay {
      RoundedRectangle(cornerRadius: 12)
        .strokeBorder(isStopped ? Theme.waiting.opacity(0.55) : Theme.border, lineWidth: 1)
        .allowsHitTesting(false)
    }
    .accessibilityElement(children: .contain)
    .accessibilityLabel("Setup of the worktree")
    .sheet(isPresented: $showsOutput) {
      DetailScreen(
        title: String(localized: "Output of the setup"),
        detail: .loaded(
          sections: [DetailSection(format: .code, text: setup.output ?? "")], isCut: false))
    }
  }
}

/// What a setup does, or why it stopped.
struct SetupStatus: View {
  let setup: Setup

  var body: some View {
    HStack(alignment: .firstTextBaseline, spacing: 9) {
      SetupMark(state: setup.state)
        // The mark has no text, so its lower edge would be on the line of the text.
        .alignmentGuide(.firstTextBaseline) { $0.height * 0.85 }
      VStack(alignment: .leading, spacing: 2) {
        Text(title)
          .font(.subheadline.weight(.semibold))
          .foregroundStyle(Theme.strong)
        if let step = setup.step {
          Text(verbatim: step)
            .font(.footnote.monospaced())
            .foregroundStyle(Theme.soft)
            .lineLimit(2)
        }
        if setup.state == .stopped, let message = setup.message {
          Text(verbatim: message)
            .font(.footnote)
            .lineLimit(6)
        }
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .accessibilityElement(children: .combine)
  }

  private var title: LocalizedStringKey {
    switch setup.state {
    case .running, .unknown: "Setting up the worktree"
    case .stopping: "Stopping the setup"
    case .stopped: "The setup stopped"
    }
  }
}

struct SetupMark: View {
  let state: SetupState

  @ScaledMetric(relativeTo: .body) private var ringSize = 17.0

  var body: some View {
    if state == .stopped {
      StatusMark(status: .waiting)
        .accessibilityHidden(true)
    } else {
      WorkingRing()
        .frame(width: ringSize, height: ringSize)
    }
  }
}

/// The buttons that fit the state of a setup. All are off while a change is on its way.
struct SetupButtons<Others: View>: View {
  let setup: Setup
  let outbox: ActionOutbox
  let canAct: Bool
  @ViewBuilder let others: Others

  @State private var asksToStop = false

  var body: some View {
    ViewThatFits(in: .horizontal) {
      HStack(spacing: 0) { buttons }
      VStack(alignment: .leading, spacing: 0) { buttons }
    }
    .buttonStyle(CardTextButtonStyle())
    .confirmationDialog("Stop the setup?", isPresented: $asksToStop, titleVisibility: .visible) {
      Button("Stop the setup", role: .destructive) { outbox.change(setup, .stop) }
    } message: {
      Text("If the worktree does not have its files yet, Chasm removes it.")
    }
  }

  @ViewBuilder private var buttons: some View {
    let isOff = !canAct || outbox.isChanging(setup.setup)
    switch setup.state {
    case .running, .unknown:
      Button("Stop") { asksToStop = true }
        .disabled(isOff)
        .accessibilityHint("Stops the setup")
    case .stopping:
      EmptyView()
    case .stopped:
      Button("Try again") { outbox.change(setup, .retry) }
        .disabled(isOff)
      if setup.canSkip {
        Button("Skip this step") { outbox.change(setup, .skip) }
          .disabled(isOff)
      }
      // Chasm refuses it when the setup has an agent.
      if setup.agent == nil {
        Button("Remove") { outbox.change(setup, .dismiss) }
          .disabled(isOff)
      }
    }
    others
  }
}
