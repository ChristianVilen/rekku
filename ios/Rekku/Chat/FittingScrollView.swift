import SwiftUI

/// As high as its content, up to `maxHeight`. After that it scrolls, and its end fades out while
/// more content is below.
struct FittingScrollView<Content: View>: View {
  let maxHeight: CGFloat
  @ViewBuilder let content: Content

  @State private var hasMore = false

  var body: some View {
    ScrollView {
      content
    }
    .scrollBounceBehavior(.basedOnSize)
    .scrollIndicatorsFlash(onAppear: true)
    .onScrollGeometryChange(for: Bool.self) { geometry in
      geometry.contentOffset.y + geometry.containerSize.height < geometry.contentSize.height - 8
    } action: { _, isBelow in
      hasMore = isBelow
    }
    .mask {
      VStack(spacing: 0) {
        Rectangle()
        LinearGradient(colors: [.black, .black.opacity(0.15)], startPoint: .top, endPoint: .bottom)
          .frame(height: hasMore ? 32 : 0)
      }
    }
    .frame(maxHeight: maxHeight)
    .fixedSize(horizontal: false, vertical: true)
  }
}
