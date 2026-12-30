import RekkuProtocol
import SwiftUI

extension View {
  /// Puts a search field over the agent list, and shows the found chats in place of the list while
  /// the owner searches. Without the search of the server, the list stays as it is.
  func chatSearch(
    connection: ServerConnection, selected: ChatSearchList.Row.ID?,
    onOpen: @escaping (ChatSearchList.Row) -> Void
  ) -> some View {
    modifier(ChatSearch(connection: connection, selected: selected, onOpen: onOpen))
  }
}

private struct ChatSearch: ViewModifier {
  let connection: ServerConnection
  let selected: ChatSearchList.Row.ID?
  let onOpen: (ChatSearchList.Row) -> Void

  @State private var text = ""
  @State private var isSearching = false
  @FocusState private var isFocused: Bool

  func body(content: Content) -> some View {
    if connection.hasSearch {
      VStack(spacing: 0) {
        ChatSearchField(text: $text, isSearching: $isSearching, isFocused: $isFocused)
        // The agent list goes away and does not only get covered, although it loses its place. A
        // covered `List` stays in the accessibility tree, also with `accessibilityHidden` and with
        // an opacity of 0.
        if isSearching {
          ChatSearchResults(
            query: text.trimmingCharacters(in: .whitespacesAndNewlines),
            connection: connection, selected: selected
          ) { row in
            isFocused = false
            onOpen(row)
          }
        } else {
          content
        }
      }
    } else {
      content
    }
  }
}

/// Not `searchable`: the app knows only after the connection if the server has a search, and on
/// iOS 27 a system field that comes late does not show again after the owner goes back from a chat.
private struct ChatSearchField: View {
  @Binding var text: String
  /// Stays `true` without the keyboard, until **Cancel**.
  @Binding var isSearching: Bool
  @FocusState.Binding var isFocused: Bool

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    // With very large text, the field needs the whole width.
    let isLarge = dynamicTypeSize.isAccessibilitySize
    let layout =
      isLarge
      ? AnyLayout(VStackLayout(alignment: .trailing, spacing: 0))
      : AnyLayout(HStackLayout(spacing: 0))
    layout {
      HStack(spacing: 8) {
        if !isLarge {
          Image(systemName: "magnifyingglass")
            .foregroundStyle(Theme.muted)
            .accessibilityHidden(true)
        }
        TextField(
          "Search chats", text: $text,
          prompt: Text("Search chats").foregroundStyle(Theme.muted)
        )
        .foregroundStyle(Theme.text)
        .focused($isFocused)
        .submitLabel(.search)
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)
        .accessibilityAddTraits(.isSearchField)
        .frame(minHeight: 44)
        if !text.isEmpty {
          Button("Clear the search", systemImage: "xmark.circle.fill") {
            text = ""
            isFocused = true
          }
          .labelStyle(.iconOnly)
          .foregroundStyle(Theme.muted)
          .frame(minWidth: 44, minHeight: 44)
          .contentShape(.rect)
          .buttonStyle(.plain)
          .padding(.trailing, -12)
        }
      }
      .padding(.horizontal, 12)
      .background(Theme.well, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(Theme.border)
      }
      .contentShape(.rect)
      .onTapGesture { isFocused = true }
      if isSearching {
        Button("Cancel") {
          text = ""
          isFocused = false
          isSearching = false
        }
        .buttonStyle(CardTextButtonStyle())
        .keyboardShortcut(.cancelAction)
        .padding(.trailing, -10)
      }
    }
    .padding(.horizontal, 12)
    .padding(.vertical, 6)
    .onChange(of: isFocused) { _, isFocused in
      if isFocused { isSearching = true }
    }
    .onChange(of: text) { _, new in
      let limited = SearchWords.limitedQuery(new)
      if limited != new { text = limited }
    }
  }
}

private struct ChatSearchResults: View {
  let query: String
  let connection: ServerConnection
  let selected: ChatSearchList.Row.ID?
  let onOpen: (ChatSearchList.Row) -> Void

  private struct Run: Equatable {
    let query: String
    let isReady: Bool
    let attempt: Int
  }

  @State private var search = ChatSearchModel()
  @State private var attempt = 0

  var body: some View {
    let isCurrent = search.answeredQuery == query
    let list = makeList(isCurrent: isCurrent)
    let isEmpty = list.open.isEmpty && list.others.isEmpty
    let phaseRow = SearchPhaseRow(
      phase: search.phase, isIndexing: search.isIndexing, isEmpty: isEmpty,
      onRetry: { attempt += 1 }
    )
    .modifier(PlainListRow())
    List {
      // A problem comes first, because a long list of open chats would hide it. The progress comes
      // last, so that the rows do not move for each letter.
      if search.phase.isProblem { phaseRow }
      if !list.open.isEmpty {
        Section {
          FoundChatRows(rows: list.open, query: query, selected: selected, onOpen: onOpen)
        } header: {
          FoundChatsHeader(title: "Open chats")
        }
      }
      if !list.others.isEmpty {
        Section {
          FoundChatRows(rows: list.others, query: query, selected: selected, onOpen: onOpen)
            // The answer to the query before this one.
            .opacity(isCurrent ? 1 : 0.5)
        } header: {
          FoundChatsHeader(
            title: search.answeredQuery?.isEmpty == true ? "Latest chats" : "Past chats")
        }
      }
      if !search.phase.isProblem { phaseRow }
    }
    .listStyle(.plain)
    .environment(\.defaultMinListRowHeight, 0)
    .scrollContentBackground(.hidden)
    .scrollDismissesKeyboard(.immediately)
    .background(Theme.panel, ignoresSafeAreaEdges: .all)
    .overlay {
      if isEmpty, search.phase == .done, !search.isIndexing, isCurrent {
        ContentUnavailableView {
          Label("No chats found", systemImage: "magnifyingglass")
        } description: {
          if !query.isEmpty { Text("No open or past chat has these words.") }
        }
      }
    }
    .task(id: Run(query: query, isReady: connection.isReady, attempt: attempt)) {
      await search.run(query, on: connection)
    }
    .onChange(of: search.answeredQuery) { _, answered in
      guard answered != nil else { return }
      let list = makeList(isCurrent: true)
      let count = list.open.count + list.others.count
      AccessibilityNotification.Announcement(
        count == 1 ? String(localized: "1 chat found") : String(localized: "\(count) chats found")
      ).post()
    }
  }

  /// While the next answer loads, the open chats are those of the new query. The others stay, so
  /// that the list does not go away for each letter.
  private func makeList(isCurrent: Bool) -> (
    open: [ChatSearchList.Row], others: [ChatSearchList.Row]
  ) {
    let agents = connection.listedAgents
    if isCurrent, let results = search.results {
      let list = ChatSearchList(query: query, agents: agents, results: results)
      return (list.open, list.others)
    }
    let isWaiting = search.phase == .loading
    let open =
      query.isEmpty && isWaiting
      ? [] : ChatSearchList(query: query, agents: agents, results: nil).open
    guard isWaiting, let answered = search.answeredQuery, let results = search.results else {
      return (open, [])
    }
    let shown = Set(open.map(\.id))
    let old = ChatSearchList(query: answered, agents: agents, results: results)
    return (open, old.others.filter { !shown.contains($0.id) })
  }
}

private struct FoundChatsHeader: View {
  let title: LocalizedStringKey

  var body: some View {
    Text(title)
      .font(.footnote.weight(.semibold))
      .foregroundStyle(Theme.muted)
      .textCase(nil)
      .padding(.horizontal, 16)
      .padding(.vertical, 6)
      .frame(maxWidth: .infinity, alignment: .leading)
      .background(Theme.panel)
      .listRowInsets(EdgeInsets())
  }
}

private struct FoundChatRows: View {
  let rows: [ChatSearchList.Row]
  let query: String
  let selected: ChatSearchList.Row.ID?
  let onOpen: (ChatSearchList.Row) -> Void

  var body: some View {
    ForEach(rows) { row in
      let isSelected = row.id == selected
      Button {
        onOpen(row)
      } label: {
        FoundChatRow(row: row, query: query, isSelected: isSelected)
          .padding(.horizontal, 9)
          .padding(.vertical, 6)
          .background {
            RoundedRectangle(cornerRadius: 9)
              .fill(isSelected ? Theme.raised : .clear)
          }
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .accessibilityAddTraits(isSelected ? .isSelected : [])
      .padding(.horizontal, 7)
      .padding(.vertical, 1)
      .modifier(PlainListRow())
    }
  }
}

/// What the search does now, or why it has no more results.
private struct SearchPhaseRow: View {
  let phase: ChatSearchModel.Phase
  let isIndexing: Bool
  let isEmpty: Bool
  let onRetry: () -> Void

  var body: some View {
    Group {
      switch phase {
      case .loading:
        progress("Searching")
      case .done:
        if isIndexing {
          progress(
            isEmpty
              ? "Nothing found yet. The Mac still reads old chats."
              : "The Mac still reads old chats. More can show up.")
        }
      case .failed(let message):
        VStack(alignment: .leading, spacing: 2) {
          problem("The search of past chats failed.", detail: message)
          Button("Try again", action: onRetry)
            .buttonStyle(CardTextButtonStyle())
            .padding(.leading, -10)
        }
      case .offline:
        problem("No connection to Chasm. Only the open chats show.", detail: nil)
      }
    }
    .font(.footnote)
    .foregroundStyle(Theme.muted)
    .padding(.horizontal, 16)
    .padding(.vertical, 12)
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  private func progress(_ text: LocalizedStringKey) -> some View {
    HStack(spacing: 10) {
      ProgressView()
        .controlSize(.small)
      Text(text)
    }
    .accessibilityElement(children: .combine)
  }

  private func problem(_ title: LocalizedStringKey, detail: String?) -> some View {
    Label {
      VStack(alignment: .leading, spacing: 2) {
        Text(title)
          .foregroundStyle(Theme.text)
        if let detail { Text(verbatim: detail) }
      }
    } icon: {
      Image(systemName: "exclamationmark.triangle.fill")
        .foregroundStyle(Theme.waiting)
    }
    .accessibilityElement(children: .combine)
  }
}
