import RekkuProtocol
import SwiftUI

/// The model and the effort of a new agent. The default always works, also while the models load.
struct ModelChoices: View {
  let model: NewAgentModel
  let program: NewAgentModel.Program
  let isReady: Bool

  /// Goes up with each tap on **Try again**.
  @State private var tries = 0

  private struct Load: Hashable {
    let program: NewAgentModel.Program
    let isReady: Bool
    let tries: Int
  }

  var body: some View {
    let catalog = model.catalog(of: program)
    VStack(alignment: .leading, spacing: 8) {
      ChoicePair {
        FormPart(title: "Model") {
          ModelMenu(
            models: catalog.models, chosen: model.chosenModel(for: program),
            onChoose: { model.choose(model: $0, for: program) })
        }
        FormPart(title: "Effort") {
          EffortMenu(
            model: model.effectiveModel(for: program), chosen: model.chosenEffort(for: program),
            onChoose: { model.choose(effort: $0, for: program) })
        }
      }
      if catalog.isLoading, catalog.models.isEmpty {
        HStack(spacing: 8) {
          ProgressView()
            .controlSize(.small)
          Text("Loading the models")
        }
        .font(.footnote)
        .foregroundStyle(Theme.muted)
        .frame(minHeight: 44)
      } else if let problem = catalog.problem {
        LoadProblem(problem: problem) { tries += 1 }
      }
    }
    .task(id: Load(program: program, isReady: isReady, tries: tries)) {
      await model.loadModels(of: program)
    }
  }
}

private struct LoadProblem: View {
  let problem: String
  let onRetry: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Text("The models did not load. \(problem)")
        .font(.footnote)
        .foregroundStyle(Theme.muted)
      Button("Try again", action: onRetry)
        .buttonStyle(CardTextButtonStyle())
        .accessibilityLabel("Try again to load the models")
        .padding(.leading, -10)
    }
    .onAppear {
      AccessibilityNotification.Announcement(String(localized: "The models did not load")).post()
    }
  }
}

private struct ModelMenu: View {
  let models: [AgentModel]
  let chosen: AgentModel?
  let onChoose: (AgentModel?) -> Void

  var body: some View {
    let defaultName = models.first(where: \.isDefault)?.name
    ChoiceMenu(
      title: "Model", value: chosen?.name ?? String(localized: "Default"),
      detail: chosen == nil ? defaultName : nil, isOff: models.isEmpty && chosen == nil
    ) {
      MenuChoice(
        name: String(localized: "Default"), detail: defaultName, isSelected: chosen == nil
      ) { onChoose(nil) }
      ForEach(models) { model in
        MenuChoice(
          name: model.name, detail: model.description, isSelected: model.model == chosen?.model
        ) { onChoose(model) }
      }
    }
  }
}

private struct EffortMenu: View {
  /// The model that the agent starts with. `nil` when the app does not know it.
  let model: AgentModel?
  let chosen: String?
  let onChoose: (String?) -> Void

  var body: some View {
    let efforts = model?.efforts ?? []
    let defaultName = model?.defaultEffort.map(EffortName.text)
    let hasNone = model != nil && efforts.isEmpty
    ChoiceMenu(
      title: "Effort", value: chosen.map(EffortName.text) ?? String(localized: "Default"),
      detail: chosen != nil
        ? nil : hasNone ? String(localized: "None for this model") : defaultName,
      isOff: efforts.isEmpty && chosen == nil
    ) {
      MenuChoice(
        name: String(localized: "Default"), detail: defaultName, isSelected: chosen == nil
      ) { onChoose(nil) }
      ForEach(efforts, id: \.self) { effort in
        MenuChoice(name: EffortName.text(for: effort), isSelected: effort == chosen) {
          onChoose(effort)
        }
      }
    }
  }
}

/// A row of a menu, with a check mark when it is selected.
private struct MenuChoice: View {
  let name: String
  var detail: String? = nil
  let isSelected: Bool
  let onChoose: () -> Void

  var body: some View {
    Toggle(isOn: Binding(get: { isSelected }, set: { _ in onChoose() })) {
      Text(verbatim: name)
      if let detail { Text(verbatim: detail) }
    }
  }
}
