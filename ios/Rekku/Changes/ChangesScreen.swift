import RekkuProtocol
import SwiftUI

/// The changed files of one agent and their diffs, over the full screen: side by side in a wide
/// window, else one after the other.
struct ChangesScreen: View {
  let connection: ServerConnection

  @State private var model: ChangesModel
  @State private var width: CGFloat = 0
  @Environment(\.horizontalSizeClass) private var horizontalSizeClass
  @Environment(\.dismiss) private var dismiss

  /// Below this, a diff next to the list has no room for its lines.
  private static let minWideWidth: CGFloat = 680

  init(target: ChangesTarget, connection: ServerConnection) {
    self.connection = connection
    _model = State(initialValue: ChangesModel(agent: target.agent, connection: connection))
  }

  var body: some View {
    let isWide = horizontalSizeClass == .regular && width >= Self.minWideWidth
    NavigationStack(path: $model.places) {
      HStack(spacing: 0) {
        ChangesList(model: model)
          .frame(width: isWide ? min(400, width * 0.42) : nil)
        if isWide {
          Rectangle()
            .fill(Theme.border)
            .frame(width: 1)
            .ignoresSafeArea()
          DiffPane(model: model)
        }
      }
      .background(Theme.panel, ignoresSafeAreaEdges: .all)
      .modifier(ChangesBar())
      .navigationTitle("Changes")
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
        ToolbarItem(placement: .principal) {
          ChangesTitle(connection: connection, agent: model.agent)
        }
        if connection.displayState != .connected, connection.displayState != .idle {
          ToolbarItem(placement: .topBarTrailing) {
            ConnectionStatusView(connection: connection)
          }
        }
      }
      .navigationDestination(for: ChangesModel.Place.self) { _ in
        DiffPane(model: model)
          .modifier(ChangesBar())
          .navigationTitle(model.openFile?.name ?? "")
          .toolbar {
            if let file = model.openFile {
              ToolbarItem(placement: .principal) {
                BarTitle(title: file.name, detail: file.folder)
              }
            }
          }
      }
    }
    .onGeometryChange(for: CGFloat.self, of: \.size.width) { width = $0 }
    .onChange(of: isWide, initial: true) { model.isWide = isWide }
    .modifier(ChangesReloader(model: model))
    .onDisappear { model.close() }
    .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
    .tint(Theme.accent)
  }
}

/// A view modifier of its own, because the agent list changes often.
private struct ChangesReloader: ViewModifier {
  let model: ChangesModel

  func body(content: Content) -> some View {
    content.onChange(of: model.circumstances, initial: true) { old, new in
      model.circumstancesDidChange(from: old, to: new)
    }
  }
}

private struct ChangesBar: ViewModifier {
  func body(content: Content) -> some View {
    content
      .navigationBarTitleDisplayMode(.inline)
      .toolbarBackground(Theme.panel, for: .navigationBar)
      .toolbarBackgroundVisibility(.visible, for: .navigationBar)
  }
}

private struct ChangesTitle: View {
  let connection: ServerConnection
  let agent: AgentID

  var body: some View {
    BarTitle(
      title: String(localized: "Changes"), detail: connection.agent(for: agent)?.chatTitle)
  }
}

private struct BarTitle: View {
  let title: String
  let detail: String?

  var body: some View {
    VStack(spacing: 1) {
      Text(verbatim: title)
        .font(.headline)
        .foregroundStyle(Theme.strong)
        .truncationMode(.middle)
        .accessibilityAddTraits(.isHeader)
      if let detail {
        Text(verbatim: detail)
          .font(.caption)
          .foregroundStyle(Theme.muted)
          .truncationMode(.middle)
      }
    }
    .lineLimit(1)
    // A navigation bar does not grow with the text.
    .dynamicTypeSize(...DynamicTypeSize.xxLarge)
    .frame(minWidth: 0, maxWidth: .infinity)
    .accessibilityElement(children: .combine)
  }
}

/// A load failed, and the content before it is still on the screen.
struct ReloadProblemCard: View {
  let title: LocalizedStringKey
  let message: String
  let onRetry: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let isLarge = dynamicTypeSize.isAccessibilitySize
    let layout =
      isLarge
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
      : AnyLayout(HStackLayout(spacing: 4))
    layout {
      VStack(alignment: .leading, spacing: 2) {
        Text(title)
          .fontWeight(.semibold)
          .foregroundStyle(Theme.strong)
        Text(verbatim: message)
          .foregroundStyle(Theme.muted)
      }
      .font(.subheadline)
      .frame(maxWidth: .infinity, alignment: .leading)
      .accessibilityElement(children: .combine)
      Button("Try again", action: onRetry)
        .buttonStyle(CardTextButtonStyle())
        .padding(.leading, isLarge ? -10 : 0)
    }
    .padding(.leading, 14)
    .padding(.trailing, 4)
    .padding(.vertical, 8)
    .floatingCard()
    .padding(.horizontal, 16)
    .padding(.vertical, 8)
  }
}

#if DEBUG
  #Preview("Changes") {
    DemoAppPreview { model in
      if let connection = model.connection {
        ChangesScreen(target: ChangesTarget(agent: DemoMac.approvalAgent), connection: connection)
      }
    }
  }
#endif
