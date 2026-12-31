import SwiftUI

@main
struct RekkuApp: App {
  @UIApplicationDelegateAdaptor(RekkuAppDelegate.self) private var appDelegate
  @State private var model = Self.makeModel()

  init() {
    // SwiftUI has no way to set the colour of a system navigation title.
    let titleColor = [NSAttributedString.Key.foregroundColor: UIColor(Theme.strong)]
    UINavigationBar.appearance().titleTextAttributes = titleColor
    UINavigationBar.appearance().largeTitleTextAttributes = titleColor
  }

  /// In the `App`, this is the phase of all scenes together: active when any scene is active.
  @Environment(\.scenePhase) private var scenePhase

  var body: some Scene {
    WindowGroup {
      RootView(model: model)
    }
    .onChange(of: scenePhase, initial: true) { _, phase in
      appDelegate.attach(model.push)
      appDelegate.onTerminate = { model.applicationWillTerminate() }
      switch phase {
      case .active: model.sceneBecameActive()
      case .background: model.sceneEnteredBackground()
      default: break
      }
    }
  }

  private static func makeModel() -> AppModel {
    _ = LaunchClock.launch
    #if DEBUG
      if let demo = AppModel.demoIfRequested() { return demo }
    #endif
    return .live()
  }
}
