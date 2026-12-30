import RekkuProtocol
import SwiftUI

/// A chat that is not in the agent list, to read, with one button that makes it live again. Give it a
/// new identity for another chat.
struct PastChatScreen: View {
  let opened: OpenPastChat
  let connection: ServerConnection
  let onOpenAgent: (AgentID) -> Void
  let onDismiss: (() -> Void)?
  let onToggleSidebar: (() -> Void)?

  @State private var chat: PastChatModel
  /// A chat opens at its end, and `onScrollGeometryChange` reports only changes after that.
  @State private var isEndVisible = true
  @State private var topOverlayHeight: CGFloat = 0

  init(
    opened: OpenPastChat, connection: ServerConnection, actions: ActionOutbox,
    onOpenAgent: @escaping (AgentID) -> Void, onDismiss: (() -> Void)? = nil,
    onToggleSidebar: (() -> Void)? = nil
  ) {
    self.opened = opened
    self.connection = connection
    self.onOpenAgent = onOpenAgent
    self.onDismiss = onDismiss
    self.onToggleSidebar = onToggleSidebar
    _chat = State(
      initialValue: PastChatModel(
        result: opened.result, connection: connection, actions: actions))
  }

  var body: some View {
    ZStack { content }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .overlay(alignment: .top) {
        VStack(spacing: 0) {
          Rectangle()
            .fill(Theme.border)
            .frame(height: 1)
          ChasmBanner(chasm: connection.chasm)
        }
        .onGeometryChange(for: CGFloat.self, of: \.size.height) { topOverlayHeight = $0 }
      }
      .safeAreaInset(edge: .bottom, spacing: 0) {
        PastChatBar(chat: chat)
          .background { ControlsBackdrop() }
      }
      .background(Theme.background, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text)
      .navigationTitle(chat.result.shownTitle)
      .navigationSubtitle(Text(verbatim: chat.result.place ?? ""))
      .navigationBarTitleDisplayMode(.inline)
      .toolbarBackground(Theme.background, for: .navigationBar)
      .toolbarBackgroundVisibility(.visible, for: .navigationBar)
      .toolbar {
        if let onToggleSidebar {
          ToolbarItem(placement: .topBarLeading) {
            Button("Toggle sidebar", systemImage: "sidebar.left", action: onToggleSidebar)
              .keyboardShortcut("\\", modifiers: .command)
          }
        }
        if connection.displayState != .connected, connection.displayState != .idle {
          ToolbarItem(placement: .topBarTrailing) {
            ConnectionStatusView(connection: connection)
          }
        }
        if let onDismiss {
          ToolbarItem(placement: .topBarTrailing) {
            Button("Close this chat", systemImage: "xmark", action: onDismiss)
          }
        }
      }
      .fullScreenCover(item: $chat.openImage) { ImageViewer(image: $0) }
      .task(id: connection.isReady) {
        if connection.isReady || chat.problem == nil { await chat.load() }
      }
      .onChange(of: opened) { _, opened in chat.show(opened.result) }
      .onChange(of: chat.openedAgent) { _, agent in
        if let agent { onOpenAgent(agent) }
      }
  }

  @ViewBuilder
  private var content: some View {
    if chat.hasLoaded {
      if chat.transcript.count == 0 {
        ContentUnavailableView("This chat has no messages", systemImage: "bubble.left")
      } else {
        ChatTranscript(
          transcript: chat.transcript, topOverlayHeight: topOverlayHeight,
          isEndVisible: $isEndVisible, onLoadDetail: nil, onOpenImage: { chat.openImage = $0 })
      }
    } else if let problem = chat.problem {
      LoadProblemView(title: "Cannot show the chat", message: problem) {
        Task { await chat.load() }
      }
    } else {
      ProgressView("Loading the chat")
    }
  }
}

/// Where the chat is, and the button that makes it live again.
private struct PastChatBar: View {
  let chat: PastChatModel

  var body: some View {
    VStack(spacing: 10) {
      if let failure = chat.failure {
        FailedActionCard(
          failure: failure, canRetry: chat.canAct, onRetry: chat.openAsAgent, onEdit: { _ in },
          onOpenImage: { _ in }, onDismiss: chat.dismissFailure)
      } else if chat.didNotAppear {
        Text("Chasm still opens this chat. It will be in the agent list soon.")
          .font(.footnote)
          .foregroundStyle(Theme.waiting)
          .multilineTextAlignment(.center)
          .fixedSize(horizontal: false, vertical: true)
      }
      Text(explanation)
        .font(.footnote)
        .foregroundStyle(Theme.muted)
        .multilineTextAlignment(.center)
        .fixedSize(horizontal: false, vertical: true)
      if let operation = chat.operation {
        Button(action: chat.openAsAgent) {
          HStack(spacing: 10) {
            if chat.isOpening {
              ProgressView()
                .tint(Theme.onAccent)
            }
            Text(operation.name)
          }
        }
        .buttonStyle(CardButtonStyle(look: .prominent))
        .disabled(chat.isOpening || !chat.canAct)
        .accessibilityValue(chat.isOpening ? "On its way" : "")
      }
    }
    .padding(.horizontal, 16)
    .padding(.top, 4)
    .padding(.bottom, 8)
    .frame(maxWidth: ChatLayout.maxWidth)
    .frame(maxWidth: .infinity)
  }

  private var explanation: LocalizedStringKey {
    switch chat.operation {
    case .restore: "This chat is archived. You can only read it."
    case .continueChat: "This chat is only in the history. You can only read it."
    // For example because its folder is gone, or because it is open on the Mac outside of Rekku.
    case nil: "You cannot continue this chat from here."
    }
  }
}
