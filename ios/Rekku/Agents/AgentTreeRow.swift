import SwiftUI

/// The part of the frame around a worktree that one list row draws. Each level of the tree is its
/// own list row, because a swipe works only on a whole row.
enum WorktreeFramePart {
  case top, middle, bottom
}

/// Puts a row at its depth in the tree, with the guide line of its project.
struct AgentTreeRow: ViewModifier {
  let part: WorktreeFramePart
  /// `true` when the worktree has the open chat.
  let isFramed: Bool
  var isSelected = false
  var minHeight: CGFloat = 44
  /// `true` for a subagent, which has its own guide line one level deeper.
  var isNested = false

  func body(content: Content) -> some View {
    content
      .padding(.leading, isNested ? 32 : 9)
      .padding(.trailing, 9)
      .frame(maxWidth: .infinity, minHeight: minHeight, alignment: .leading)
      .background(alignment: .leading) {
        if isNested {
          GuideLine()
            .padding(.leading, 17)
        }
      }
      .background {
        RoundedRectangle(cornerRadius: 9)
          .fill(isSelected ? Theme.raised : .clear)
      }
      .padding(.horizontal, 4)
      .padding(.bottom, part == .bottom ? 4 : 0)
      .background {
        if isFramed {
          WorktreeFrame(part: part)
            .stroke(Theme.border, lineWidth: 1)
        }
      }
      .padding(.leading, 30)
      .padding(.trailing, 10)
      .padding(.bottom, part == .bottom ? 8 : 0)
      .background(alignment: .leading) {
        GuideLine()
          .padding(.leading, 21)
      }
      .modifier(PlainListRow())
  }
}

private struct GuideLine: View {
  var body: some View {
    Rectangle()
      .fill(Theme.border)
      .frame(width: 1)
      .accessibilityHidden(true)
  }
}

/// A row without the insets, the separator, and the background of a system list.
struct PlainListRow: ViewModifier {
  func body(content: Content) -> some View {
    content
      .listRowInsets(EdgeInsets())
      .listRowSeparator(.hidden)
      // Not clear: a row that a long press lifts out of the list would be black in part.
      .listRowBackground(Theme.panel)
  }
}

private struct WorktreeFrame: Shape {
  let part: WorktreeFramePart

  func path(in rect: CGRect) -> Path {
    let rect = rect.insetBy(dx: 0.5, dy: 0)
    let radius: CGFloat = 12
    var path = Path()
    switch part {
    case .top:
      path.move(to: CGPoint(x: rect.minX, y: rect.maxY))
      path.addArc(
        tangent1End: CGPoint(x: rect.minX, y: rect.minY + 0.5),
        tangent2End: CGPoint(x: rect.maxX, y: rect.minY + 0.5), radius: radius)
      path.addArc(
        tangent1End: CGPoint(x: rect.maxX, y: rect.minY + 0.5),
        tangent2End: CGPoint(x: rect.maxX, y: rect.maxY), radius: radius)
      path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
    case .middle:
      path.move(to: CGPoint(x: rect.minX, y: rect.minY))
      path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
      path.move(to: CGPoint(x: rect.maxX, y: rect.minY))
      path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
    case .bottom:
      path.move(to: CGPoint(x: rect.minX, y: rect.minY))
      path.addArc(
        tangent1End: CGPoint(x: rect.minX, y: rect.maxY - 0.5),
        tangent2End: CGPoint(x: rect.maxX, y: rect.maxY - 0.5), radius: radius)
      path.addArc(
        tangent1End: CGPoint(x: rect.maxX, y: rect.maxY - 0.5),
        tangent2End: CGPoint(x: rect.maxX, y: rect.minY), radius: radius)
      path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY))
    }
    return path
  }
}
