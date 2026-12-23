import RekkuProtocol
import SwiftUI

struct SiblingAgent: Equatable {
  let agent: AgentID
  let title: String
  let status: AgentStatus
  let isCurrent: Bool
}

/// Vertical pull-up detents on `ComposeBox`: short pull reveals quick prompts, deeper pull opens
/// the full Skills sheet.
enum ComposePullDetent: Equatable {
  case quickPrompts
  case skills
}

struct SiblingSwipePreview: Equatable {
  let title: String
  let status: AgentStatus
  let targetIndex: Int
  let totalCount: Int
}

enum ComposeGestureFeedback: Equatable {
  case siblingSwipe(SiblingSwipePreview)
  case pullUp(ComposePullDetent, canOpenSkills: Bool)
}

/// The horizontal agent swipe and the upward pull on the compose box. Keeps the drag offset in its
/// own view, so that a drag does not redraw the compose box on each frame.
struct ComposePillGestures: ViewModifier {
  let isInteractive: Bool
  let siblingAgents: [SiblingAgent]
  let onSelectSibling: ((AgentID) -> Void)?
  let onPullQuickPrompts: (() -> Void)?
  let onPullSkills: (() -> Void)?
  let onGestureFeedback: ((ComposeGestureFeedback?) -> Void)?

  private var canOpenSkills: Bool { onPullSkills != nil }

  private enum DragAxis {
    case horizontal
    case vertical
  }

  /// SwiftUI resets it also when the system cancels the touch. `onEnded` does not run then.
  @GestureState private var isTouching = false
  @State private var dragX: CGFloat = 0
  @State private var dragY: CGFloat = 0
  @State private var activeAxis: DragAxis?
  @State private var detentSoftCount = 0
  @State private var detentMediumCount = 0
  @State private var lastHorizontalStep = 0
  @State private var lastPullDetent: ComposePullDetent?

  func body(content: Content) -> some View {
    content
      .offset(x: dragX, y: dragY)
      .simultaneousGesture(
        DragGesture(minimumDistance: 10)
          .updating($isTouching) { _, isTouching, _ in isTouching = true }
          .onChanged(handleDragChanged)
          .onEnded(handleDragEnded)
      )
      .onChange(of: isTouching) { _, isTouching in
        // After a normal end, `onEnded` has already cleared the axis.
        if !isTouching, activeAxis != nil { reset(animated: true) }
      }
      .onChange(of: isInteractive) { _, interactive in
        if !interactive {
          reset(animated: false)
        }
      }
      .onDisappear {
        reset(animated: false)
      }
      .sensoryFeedback(.impact(flexibility: .soft), trigger: detentSoftCount)
      .sensoryFeedback(.impact(weight: .medium), trigger: detentMediumCount)
  }

  private func handleDragChanged(_ value: DragGesture.Value) {
    guard isInteractive else { return }
    let dx = value.translation.width
    let dy = value.translation.height

    if activeAxis == nil {
      if abs(dx) > abs(dy), siblingAgents.count > 1, onSelectSibling != nil {
        activeAxis = .horizontal
      } else if dy < -10, onPullQuickPrompts != nil || canOpenSkills {
        activeAxis = .vertical
      } else {
        return
      }
    }

    switch activeAxis {
    case .horizontal:
      guard let currentIndex = siblingAgents.firstIndex(where: \.isCurrent) else { return }
      let atStart = currentIndex == 0 && dx > 0
      let atEnd = currentIndex == siblingAgents.count - 1 && dx < 0
      dragX = (atStart || atEnd) ? rubberband(dx, limit: 16) : max(-34, min(34, dx * 0.4))

      let step = dx < -36 ? 1 : (dx > 36 ? -1 : 0)
      let targetIndex = min(max(currentIndex + step, 0), siblingAgents.count - 1)
      let target = siblingAgents[targetIndex]
      onGestureFeedback?(
        .siblingSwipe(
          SiblingSwipePreview(
            title: target.title,
            status: target.status,
            targetIndex: targetIndex,
            totalCount: siblingAgents.count
          )
        )
      )

      if step != 0, targetIndex != currentIndex, step != lastHorizontalStep {
        lastHorizontalStep = step
        detentSoftCount += 1
      } else if step == 0 {
        lastHorizontalStep = 0
      }

    case .vertical:
      let pull = max(0, -dy)
      dragY = -rubberband(pull, limit: 18)

      let detent: ComposePullDetent?
      if canOpenSkills, pull > 76 {
        detent = .skills
      } else if onPullQuickPrompts != nil, pull > 28 {
        detent = .quickPrompts
      } else {
        detent = nil
      }

      if let detent {
        onGestureFeedback?(.pullUp(detent, canOpenSkills: canOpenSkills))
      } else {
        onGestureFeedback?(nil)
      }

      if detent != lastPullDetent {
        if detent == .skills {
          detentMediumCount += 1
        } else if detent == .quickPrompts {
          detentSoftCount += 1
        }
        lastPullDetent = detent
      }

    case nil:
      break
    }
  }

  private func handleDragEnded(_ value: DragGesture.Value) {
    let axis = activeAxis
    let dx = value.translation.width
    let dy = value.translation.height
    let predictedX = value.predictedEndTranslation.width
    let predictedY = value.predictedEndTranslation.height

    reset(animated: true)

    switch axis {
    case .horizontal:
      guard let currentIndex = siblingAgents.firstIndex(where: \.isCurrent) else { return }
      let step: Int
      if dx < -46 || predictedX < -76 {
        step = 1
      } else if dx > 46 || predictedX > 76 {
        step = -1
      } else {
        step = 0
      }
      let targetIndex = currentIndex + step
      guard step != 0, siblingAgents.indices.contains(targetIndex) else { return }
      detentMediumCount += 1
      onSelectSibling?(siblingAgents[targetIndex].agent)

    case .vertical:
      let pull = -dy
      if canOpenSkills, pull > 76 || predictedY < -130 {
        onPullSkills?()
      } else if pull > 28 || predictedY < -55 {
        onPullQuickPrompts?()
      }

    case nil:
      break
    }
  }

  private func reset(animated: Bool) {
    activeAxis = nil
    lastHorizontalStep = 0
    lastPullDetent = nil
    onGestureFeedback?(nil)
    if animated {
      withAnimation(.spring(duration: 0.24, bounce: 0)) {
        dragX = 0
        dragY = 0
      }
    } else {
      dragX = 0
      dragY = 0
    }
  }

  private func rubberband(_ offset: CGFloat, limit: CGFloat) -> CGFloat {
    let magnitude = abs(offset)
    let damped = (magnitude * limit) / (magnitude + limit * 2.2)
    return offset < 0 ? -damped : damped
  }
}

struct ComposeGestureHUD: View {
  let feedback: ComposeGestureFeedback?

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack {
      if let feedback {
        switch feedback {
        case .siblingSwipe(let preview):
          SiblingSwipeHUDCard(preview: preview)
            .padding(.bottom, 8)
            .transition(hudTransition)
        case .pullUp(let detent, let canOpenSkills):
          ComposePullHintPill(detent: detent, canOpenSkills: canOpenSkills)
            .padding(.bottom, 8)
            .transition(hudTransition)
        }
      }
    }
    .allowsHitTesting(false)
    .animation(.spring(duration: 0.2, bounce: 0), value: feedback)
  }

  private var hudTransition: AnyTransition {
    reduceMotion
      ? .opacity
      : .opacity
        .combined(with: .scale(scale: 0.94, anchor: .bottom))
        .combined(with: .offset(y: 6))
  }
}

private struct SiblingSwipeHUDCard: View {
  let preview: SiblingSwipePreview

  var body: some View {
    HStack(spacing: 10) {
      HStack(spacing: 6) {
        StatusMark(status: preview.status, size: 13)
        Text(preview.title)
          .font(.footnote.weight(.semibold))
          .lineLimit(1)
      }

      if preview.totalCount > 8 {
        Text("\(preview.targetIndex + 1)/\(preview.totalCount)")
          .font(.caption2.weight(.semibold))
          .monospacedDigit()
          .foregroundStyle(Theme.muted)
      } else if preview.totalCount > 1 {
        HStack(spacing: 4) {
          ForEach(0..<preview.totalCount, id: \.self) { index in
            Circle()
              .fill(index == preview.targetIndex ? Theme.accent : Theme.border)
              .frame(
                width: index == preview.targetIndex ? 6.5 : 5,
                height: index == preview.targetIndex ? 6.5 : 5
              )
          }
        }
      }
    }
    .padding(.horizontal, 14)
    .padding(.vertical, 9)
    .floatingCard()
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
  }
}

private struct ComposePullHintPill: View {
  let detent: ComposePullDetent
  let canOpenSkills: Bool

  var body: some View {
    let isSkills = detent == .skills && canOpenSkills
    HStack(spacing: 6) {
      Image(systemName: isSkills ? "sparkles" : "bolt.fill")
        .font(.caption.weight(.semibold))
        .foregroundStyle(isSkills ? Theme.accent : Theme.muted)
      Text(label(isSkills: isSkills))
        .font(.footnote.weight(.semibold))
        .foregroundStyle(isSkills ? Theme.accent : Theme.text)
    }
    .padding(.horizontal, 13)
    .padding(.vertical, 8)
    .floatingCard(border: isSkills ? Theme.accent : Theme.border)
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
  }

  private func label(isSkills: Bool) -> LocalizedStringKey {
    if isSkills {
      return "Release for Skills"
    }
    if canOpenSkills {
      return "Quick prompts · pull higher for Skills"
    }
    return "Release for Quick prompts"
  }
}
