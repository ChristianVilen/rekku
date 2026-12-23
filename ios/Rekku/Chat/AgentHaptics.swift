import CoreHaptics
import Foundation

/// Subtle `CoreHaptics` cues for live agent state changes that standard `sensoryFeedback` cannot
/// express, such as a double-tap attention pulse when an agent flips to waiting.
@MainActor
final class AgentHaptics {
  static let shared = AgentHaptics()

  private var engine: CHHapticEngine?

  private init() {}

  func playWaitingAttention() {
    guard CHHapticEngine.capabilitiesForHardware().supportsHaptics else { return }
    guard let engine = ensureEngine() else { return }

    let first = CHHapticEvent(
      eventType: .hapticTransient,
      parameters: [
        CHHapticEventParameter(parameterID: .hapticIntensity, value: 0.55),
        CHHapticEventParameter(parameterID: .hapticSharpness, value: 0.55),
      ],
      relativeTime: 0
    )
    let second = CHHapticEvent(
      eventType: .hapticTransient,
      parameters: [
        CHHapticEventParameter(parameterID: .hapticIntensity, value: 0.72),
        CHHapticEventParameter(parameterID: .hapticSharpness, value: 0.68),
      ],
      relativeTime: 0.11
    )

    do {
      let pattern = try CHHapticPattern(events: [first, second], parameters: [])
      let player = try engine.makePlayer(with: pattern)
      try player.start(atTime: CHHapticTimeImmediate)
    } catch {
      // Haptics are optional polish; ignore transient engine failures.
    }
  }

  private func ensureEngine() -> CHHapticEngine? {
    if let engine {
      try? engine.start()
      return engine
    }
    do {
      let created = try CHHapticEngine()
      created.isAutoShutdownEnabled = true
      created.stoppedHandler = { [weak self] _ in
        Task { @MainActor [weak self] in
          self?.engine = nil
        }
      }
      created.resetHandler = { [weak self] in
        Task { @MainActor [weak self] in
          try? self?.engine?.start()
        }
      }
      try created.start()
      engine = created
      return created
    } catch {
      return nil
    }
  }
}
