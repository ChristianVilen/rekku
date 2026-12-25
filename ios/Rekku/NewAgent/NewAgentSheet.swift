import RekkuProtocol
import SwiftUI

/// Starts a new agent: its project, its program, its place, its model, and its first prompt.
struct NewAgentSheet: View {
  let model: NewAgentModel
  let connection: ServerConnection
  /// The project of the open chat.
  let openChatProject: AgentProject.ID?

  @Environment(\.dismiss) private var dismiss
  @State private var dictator = SpeechDictator()
  @State private var startsAfterDictation = false
  @State private var openImage: ChatImage?

  var body: some View {
    let project = model.project(openChatProject: openChatProject)
    NavigationStack {
      ScrollView {
        if let project {
          VStack(alignment: .leading, spacing: 20) {
            NewAgentChoices(
              model: model, projects: connection.projects,
              projectDetails: connection.detailsOfRepeatedProjects, project: project)
            ModelChoices(
              model: model, program: model.program(in: project), isReady: connection.isReady)
            FormPart(title: "First prompt") {
              PromptField(
                draft: model.draft, dictator: dictator, contextualStrings: [project.name],
                onOpenImage: { openImage = $0 })
            }
          }
          .disabled(model.sending != nil)
          .padding(16)
        } else {
          ContentUnavailableView(
            "No projects", systemImage: "folder",
            description: Text("Open a project in Chasm on the Mac first."))
        }
      }
      .scrollBounceBehavior(.basedOnSize)
      .safeAreaInset(edge: .bottom, spacing: 0) {
        StartStatus(model: model, isReady: connection.isReady)
      }
      .background(Theme.panel, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text, Theme.muted, Theme.faint)
      .navigationTitle("New agent")
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
        ToolbarItem(placement: .confirmationAction) {
          let isOff = !model.canStart || startsAfterDictation || project == nil
          Button(action: start) {
            Text("Start").foregroundStyle(isOff ? Theme.faint : Theme.onAccent)
          }
          .buttonStyle(.glassProminent)
          .tint(Theme.accent)
          .keyboardShortcut(.return, modifiers: .command)
          .disabled(isOff)
        }
      }
    }
    .fullScreenCover(item: $openImage) { ImageViewer(image: $0) }
    .onAppear { model.sheetDidOpen() }
    .onDisappear {
      startsAfterDictation = false
      dictator.finish()
      model.sheetDidClose()
    }
    .onChange(of: dictator.isActive) { _, isActive in
      guard !isActive, startsAfterDictation else { return }
      startsAfterDictation = false
      // After an error, the text can miss its end.
      if dictator.state == .idle { start() }
    }
    .onChange(of: model.sending == nil) { _, isDone in
      if isDone, model.problem == nil { dismiss() }
    }
  }

  private func start() {
    if dictator.isActive {
      startsAfterDictation = true
      dictator.finish()
      return
    }
    guard let project = model.project(openChatProject: openChatProject) else { return }
    model.start(in: project)
  }
}

private struct NewAgentChoices: View {
  @Bindable var model: NewAgentModel
  let projects: [Project]
  let projectDetails: [ProjectID: String]
  let project: Project

  var body: some View {
    let kind = model.kind(in: project)
    let place = model.place(in: project)
    FormPart(title: "Project") {
      ProjectMenu(
        projects: projects, details: projectDetails, chosen: project,
        onChoose: { model.chosenProject = $0 })
    }
    FormPart(title: "Agent") {
      ChoicePair {
        ChoiceButton(title: "Claude Code", isSelected: kind == .claude) {
          model.chosenKind = .claude
        } icon: {
          AgentKindMark(kind: .claude)
        }
        ChoiceButton(title: "Antigravity", isSelected: kind == .agy) {
          model.chosenKind = .agy
        } icon: {
          AgentKindMark(kind: .agy)
        }
      }
    }
    if project.worktrees {
      FormPart(title: "Place") {
        ChoicePair {
          ChoiceButton(
            title: "New worktree", detail: "On its own branch", isSelected: place == .worktree
          ) {
            model.chosenPlace = .worktree
          } icon: {
            Image(systemName: "arrow.triangle.branch")
          }
          ChoiceButton(
            title: "Main checkout", detail: "In the main folder", isSelected: place == .main
          ) {
            model.chosenPlace = .main
          } icon: {
            Image(systemName: "folder")
          }
        }
      }
    }
  }
}

struct FormPart<Content: View>: View {
  let title: LocalizedStringKey
  @ViewBuilder let content: Content

  var body: some View {
    VStack(alignment: .leading, spacing: 8) {
      Text(title)
        .font(.subheadline.weight(.semibold))
        .foregroundStyle(Theme.muted)
        .accessibilityAddTraits(.isHeader)
      content
    }
  }
}

private struct ProjectMenu: View {
  let projects: [Project]
  /// Tells projects with the same name apart.
  let details: [ProjectID: String]
  let chosen: Project
  let onChoose: (ProjectID) -> Void

  var body: some View {
    ChoiceMenu(title: "Project", value: chosen.name, detail: details[chosen.project]) {
      ForEach(projects) { project in
        MenuChoice(
          name: project.name, detail: details[project.project],
          isSelected: project.project == chosen.project
        ) { onChoose(project.project) }
      }
    }
  }
}

/// A menu that shows its value, in the look of the other choices.
struct ChoiceMenu<Items: View>: View {
  let title: LocalizedStringKey
  let value: String
  var detail: String? = nil
  /// `true` when there is nothing to choose.
  var isOff = false
  @ViewBuilder let items: Items

  var body: some View {
    Menu {
      items
    } label: {
      HStack(spacing: 9) {
        VStack(alignment: .leading, spacing: 1) {
          Text(verbatim: value)
            .fontWeight(.semibold)
            .foregroundStyle(Theme.strong)
          if let detail {
            Text(verbatim: detail)
              .font(.footnote)
              .foregroundStyle(Theme.muted)
          }
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        Image(systemName: "chevron.up.chevron.down")
          .font(.footnote.weight(.semibold))
          .foregroundStyle(Theme.muted)
          .opacity(isOff ? 0 : 1)
          .accessibilityHidden(true)
      }
      .modifier(ChoiceFrame(isSelected: false))
    }
    // The server gives the projects in the order of Chasm's sidebar, and the models in that of the
    // agent.
    .menuOrder(.fixed)
    .disabled(isOff)
    .accessibilityLabel(Text(title))
    .accessibilityValue(Text(verbatim: [value, detail].compactMap(\.self).joined(separator: ", ")))
  }
}

/// Two choices side by side, or one under the other at large text sizes.
struct ChoicePair<Content: View>: View {
  @ViewBuilder let content: Content

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize

  var body: some View {
    let layout =
      dynamicTypeSize >= .xxLarge
      ? AnyLayout(VStackLayout(spacing: 8)) : AnyLayout(HStackLayout(spacing: 8))
    layout { content }
      .fixedSize(horizontal: false, vertical: true)
  }
}

private struct ChoiceButton<Icon: View>: View {
  let title: LocalizedStringKey
  var detail: LocalizedStringKey? = nil
  let isSelected: Bool
  let action: () -> Void
  @ViewBuilder let icon: Icon

  var body: some View {
    Button(action: action) {
      HStack(spacing: 9) {
        icon
          .accessibilityHidden(true)
        VStack(alignment: .leading, spacing: 1) {
          Text(title)
            .fontWeight(isSelected ? .semibold : .regular)
            .foregroundStyle(isSelected ? Theme.strong : Theme.text)
          if let detail {
            Text(detail)
              .font(.footnote)
              .foregroundStyle(isSelected ? Theme.soft : Theme.muted)
          }
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
      }
      .modifier(ChoiceFrame(isSelected: isSelected))
    }
    .buttonStyle(.plain)
    .accessibilityElement(children: .combine)
    .accessibilityAddTraits(isSelected ? .isSelected : [])
  }
}

private struct ChoiceFrame: ViewModifier {
  let isSelected: Bool

  func body(content: Content) -> some View {
    content
      .padding(.horizontal, 12)
      .padding(.vertical, 10)
      .frame(maxWidth: .infinity, minHeight: 50, maxHeight: .infinity)
      .background(isSelected ? Theme.raised : Theme.background, in: .rect(cornerRadius: 12))
      .overlay {
        RoundedRectangle(cornerRadius: 12)
          .strokeBorder(
            isSelected ? Theme.accent : Theme.border, lineWidth: isSelected ? 1.5 : 1)
      }
      .contentShape(.rect(cornerRadius: 12))
  }
}

/// Under the sheet: the progress of a start, or why it cannot go on.
private struct StartStatus: View {
  let model: NewAgentModel
  let isReady: Bool

  var body: some View {
    ZStack {
      if let start = model.sending {
        StatusCard(
          text: !isReady
            ? "Waiting for the connection to Chasm…"
            : start.request.place == .worktree
              ? "Chasm names the branch…" : "Chasm starts the agent…",
          showsProgress: true)
      } else if let problem = model.problem {
        ProblemCard(title: String(localized: "The new agent did not start"), message: problem) {
          Button("Dismiss") { model.dismissProblem() }
        }
      } else if !isReady {
        StatusCard(text: "No connection to Chasm", showsProgress: false)
      }
    }
    .padding(.horizontal, 16)
    .padding(.vertical, 8)
  }
}

private struct StatusCard: View {
  let text: LocalizedStringResource
  let showsProgress: Bool

  var body: some View {
    HStack(spacing: 10) {
      if showsProgress {
        ProgressView()
          .controlSize(.small)
      }
      Text(text)
        .font(.subheadline)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
    .padding(.horizontal, 14)
    .padding(.vertical, 10)
    .frame(minHeight: 44)
    .floatingCard()
    .accessibilityElement(children: .combine)
    .onAppear { AccessibilityNotification.Announcement(String(localized: text)).post() }
  }
}
