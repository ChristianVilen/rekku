import SwiftUI

enum SidebarMetrics {
  static let minWidth: CGFloat = 200
  static let defaultWidth: CGFloat = 320
  static let maxWidth: CGFloat = 440
  static let collapseThreshold: CGFloat = 140
  static let coordinateSpaceName = "rekku.split"
}

/// The sidebar and the chats on iPad. During a drag only a guide line moves, and the new width
/// applies on release, so the list and the chat do not lay out for each frame.
struct ResizableSplitView<Sidebar: View, Detail: View>: View {
  @Binding var isSidebarOpen: Bool
  @Binding var sidebarWidth: Double
  @ViewBuilder let sidebar: () -> Sidebar
  @ViewBuilder let detail: () -> Detail

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    GeometryReader { geometry in
      let maxAllowed = max(
        SidebarMetrics.minWidth,
        min(SidebarMetrics.maxWidth, geometry.size.width * 0.48))
      let clampedWidth = min(max(CGFloat(sidebarWidth), SidebarMetrics.minWidth), maxAllowed)

      HStack(spacing: 0) {
        if isSidebarOpen {
          sidebar()
            .frame(width: clampedWidth)
            .transition(reduceMotion ? .opacity : .move(edge: .leading))
          Rectangle()
            .fill(Theme.border)
            .frame(width: 1)
            .ignoresSafeArea()
        }
        detail()
          .frame(maxWidth: .infinity, maxHeight: .infinity)
      }
      .coordinateSpace(name: SidebarMetrics.coordinateSpaceName)
      .overlay(alignment: .leading) {
        if isSidebarOpen {
          SidebarResizeOverlay(
            currentWidth: clampedWidth,
            maxAllowed: maxAllowed,
            onCommitWidth: { newWidth in
              sidebarWidth = Double(newWidth)
            },
            onCollapse: {
              withAnimation(.spring(duration: 0.25, bounce: 0)) {
                isSidebarOpen = false
              }
            })
        }
      }
      .animation(.spring(duration: 0.25, bounce: 0), value: isSidebarOpen)
    }
  }
}

/// Owns the per-frame drag state in its own view so dragging the sidebar divider never
/// invalidates the sidebar list or the chat until release.
private struct SidebarResizeOverlay: View {
  let currentWidth: CGFloat
  let maxAllowed: CGFloat
  let onCommitWidth: (CGFloat) -> Void
  let onCollapse: () -> Void

  @State private var dragStartWidth: CGFloat?
  @State private var rawProposedWidth: CGFloat?

  private var isDragging: Bool {
    dragStartWidth != nil
  }

  private var willCollapse: Bool {
    guard let raw = rawProposedWidth else { return false }
    return raw < SidebarMetrics.collapseThreshold
  }

  private var guideX: CGFloat {
    guard let raw = rawProposedWidth else { return currentWidth }
    if raw < SidebarMetrics.collapseThreshold {
      return max(0, raw)
    }
    return min(max(raw, SidebarMetrics.minWidth), maxAllowed)
  }

  var body: some View {
    ZStack(alignment: .leading) {
      if isDragging {
        if willCollapse {
          Rectangle()
            .fill(Theme.strong.opacity(0.08))
            .frame(width: currentWidth)
            .ignoresSafeArea()
            .allowsHitTesting(false)
        }
        Rectangle()
          .fill(willCollapse ? Theme.muted : Theme.accent)
          .frame(width: 2)
          .ignoresSafeArea()
          .offset(x: guideX - 1)
          .allowsHitTesting(false)
      }

      ZStack {
        Color.clear
        Capsule()
          .fill(isDragging && !willCollapse ? Theme.accent : Theme.faint)
          .frame(width: isDragging ? 5 : 4, height: isDragging ? 48 : 34)
          .animation(.spring(duration: 0.18, bounce: 0), value: isDragging)
      }
      .frame(width: 24)
      .frame(maxHeight: .infinity)
      .contentShape(.rect)
      .padding(.top, 56)
      .offset(x: guideX - 12)
      .gesture(
        DragGesture(minimumDistance: 2, coordinateSpace: .named(SidebarMetrics.coordinateSpaceName))
          .onChanged { value in
            if dragStartWidth == nil {
              dragStartWidth = currentWidth
            }
            guard let start = dragStartWidth else { return }
            rawProposedWidth = start + value.translation.width
          }
          .onEnded { value in
            let start = dragStartWidth ?? currentWidth
            let finalRaw = start + value.translation.width
            dragStartWidth = nil
            rawProposedWidth = nil
            if finalRaw < SidebarMetrics.collapseThreshold {
              onCollapse()
            } else {
              let finalWidth = min(max(finalRaw, SidebarMetrics.minWidth), maxAllowed)
              onCommitWidth(finalWidth)
            }
          }
      )
      .onTapGesture(count: 2) {
        onCommitWidth(min(SidebarMetrics.defaultWidth, maxAllowed))
      }
      .sensoryFeedback(.selection, trigger: isDragging)
      .sensoryFeedback(.impact(weight: .light), trigger: willCollapse)
      .accessibilityElement()
      .accessibilityLabel("Sidebar width")
      .accessibilityValue("\(Int(currentWidth)) points")
      .accessibilityAdjustableAction { direction in
        switch direction {
        case .increment:
          onCommitWidth(min(currentWidth + 30, maxAllowed))
        case .decrement:
          onCommitWidth(max(currentWidth - 30, SidebarMetrics.minWidth))
        @unknown default:
          break
        }
      }
    }
  }
}
