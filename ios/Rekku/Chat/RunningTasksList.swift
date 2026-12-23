import RekkuProtocol
import SwiftUI

/// The background commands and the subagents that run now, each with its own **Stop**. Many of them
/// are one line that opens with a tap.
struct RunningTasksList: View {
  let chat: ChatModel
  /// The most tasks that show without a tap.
  let mostRows: Int
  let maxHeight: CGFloat

  @State private var isOpen = false

  var body: some View {
    let tasks = chat.tasks
    if !tasks.isEmpty {
      let folds = tasks.count > mostRows
      VStack(spacing: 0) {
        if folds {
          TasksHeader(count: tasks.count, isOpen: $isOpen)
        }
        if isOpen || !folds {
          FittingScrollView(maxHeight: maxHeight) {
            VStack(spacing: 0) {
              ForEach(tasks) { task in
                TaskRow(
                  task: task, isStopping: chat.isStopping(task), canAct: chat.canAct,
                  onStop: { chat.stop(task) })
              }
            }
          }
        }
      }
      .background(Theme.panel, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(Theme.border, lineWidth: 1)
          .allowsHitTesting(false)
      }
      .padding(.bottom, 8)
      .onChange(of: folds) { _, folds in
        if !folds { isOpen = false }
      }
    }
  }
}

private struct TasksHeader: View {
  let count: Int
  @Binding var isOpen: Bool

  var body: some View {
    Button {
      isOpen.toggle()
    } label: {
      HStack(spacing: 8) {
        Image(systemName: "gearshape.2")
          .foregroundStyle(Theme.muted)
          .accessibilityHidden(true)
        Text("\(count) running tasks")
          .minimumScaleFactor(0.5)
          .frame(maxWidth: .infinity, alignment: .leading)
        Image(systemName: "chevron.up")
          .font(.footnote.weight(.semibold))
          .foregroundStyle(Theme.muted)
          .rotationEffect(.degrees(isOpen ? 180 : 0))
          .accessibilityHidden(true)
      }
      .font(.subheadline)
      .padding(.horizontal, 14)
      .padding(.vertical, 8)
      .frame(minHeight: 44)
      .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .accessibilityValue(isOpen ? Text("Open") : Text("Closed"))
  }
}

private struct TaskRow: View {
  let task: RunningTask
  let isStopping: Bool
  let canAct: Bool
  let onStop: () -> Void

  @State private var asksToStop = false
  @ScaledMetric(relativeTo: .subheadline) private var iconWidth = 24.0
  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let isLarge = dynamicTypeSize.isAccessibilitySize
    let rowLayout =
      isLarge
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
      : AnyLayout(HStackLayout(spacing: 8))
    let textLayout =
      isLarge
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 2))
      : AnyLayout(HStackLayout(spacing: 8))
    rowLayout {
      textLayout {
        Label {
          Text(verbatim: task.title)
            .lineLimit(isLarge ? 3 : 1)
            .truncationMode(.middle)
        } icon: {
          Image(systemName: symbol)
            .foregroundStyle(Theme.muted)
            .accessibilityLabel(kindText)
        }
        .labelIconToTitleSpacing(8)
        .labelReservedIconWidth(iconWidth)
        .frame(maxWidth: .infinity, alignment: .leading)
        if let since = task.sinceDate {
          Text(since, style: .timer)
            .monospacedDigit()
            .foregroundStyle(Theme.muted)
            .lineLimit(1)
            .fixedSize()
        }
      }
      .accessibilityElement(children: .combine)
      if task.canStop {
        Button {
          asksToStop = true
        } label: {
          Text(isStopping ? "Stopping…" : "Stop")
        }
        .buttonStyle(CardTextButtonStyle())
        .fixedSize()
        .padding(.leading, isLarge ? -10 : 0)
        .disabled(isStopping || !canAct)
        .accessibilityLabel("Stop the task \(task.title)")
        .confirmationDialog(
          "Stop “\(task.title)”?", isPresented: $asksToStop, titleVisibility: .visible
        ) {
          Button("Stop the task", role: .destructive, action: onStop)
        } message: {
          Text("A stopped task cannot continue.")
        }
      }
    }
    .font(.subheadline)
    .padding(.leading, 14)
    .padding(.trailing, task.canStop && !isLarge ? 4 : 14)
    .padding(.top, isLarge ? 8 : 0)
    .frame(minHeight: 44)
  }

  private var symbol: String {
    switch task.kind {
    case .command: "terminal"
    case .subagent: "person.2"
    case .other, .unknown: "gearshape"
    }
  }

  private var kindText: Text {
    switch task.kind {
    case .command: Text("Background command")
    case .subagent: Text("Subagent")
    case .other, .unknown: Text("Task")
    }
  }
}
