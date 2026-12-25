import SwiftUI

/// The colours of Catppuccin Frappé by role. The roles are those of `build` in Chasm's
/// `scheme/catppuccin.rs`. The app has no light mode.
enum Theme {
  // MARK: Surfaces

  /// Behind a chat.
  static let background = Color(hex: 0x303446)
  /// The agent list, cards, and the compose box.
  static let panel = Color(hex: 0x292C3C)
  /// Code and diffs.
  static let well = Color(hex: 0x232634)
  /// Prompts, plain buttons, and the selected row. `muted` and `faint` text is too dark on it, so
  /// use `soft` there.
  static let raised = Color(hex: 0x414559)
  static let border = Color(hex: 0x51576D)
  /// The shadow of a floating card, and what dims the app behind a dialog. Use it with an opacity.
  static let shade = Color(hex: 0x000000)

  // MARK: Text

  /// Titles and bold text.
  static let strong = Color(hex: 0xD1D9F7)
  static let text = Color(hex: 0xC6D0F5)
  static let soft = Color(hex: 0xB5BFE2)
  static let muted = Color(hex: 0xA5ADCE)
  static let faint = Color(hex: 0x949CBB)

  // MARK: Meaning

  static let accent = Color(hex: 0x8CAAEE)
  /// Text on `accent`, `waiting`, and `failure`. White has too little contrast on them.
  static let onAccent = Color(hex: 0x232634)
  static let working = Color(hex: 0xA6D189)
  static let waiting = Color(hex: 0xE5C890)
  static let done = Color(hex: 0x81C8BE)
  static let failure = Color(hex: 0xE78284)
  static let added = Color(hex: 0xA6D189)
  static let removed = Color(hex: 0xE78284)
  static let claude = Color(hex: 0xEF9F76)
  static let antigravity = Color(hex: 0x8CAAEE)

  // MARK: Swipe buttons

  // Darker than the blue and the mauve of Catppuccin, because their label is always white.
  static let snoozeAction = Color(hex: 0x4F6396)
  static let archiveAction = Color(hex: 0x7A5390)
}

extension Color {
  fileprivate init(hex: UInt32) {
    self.init(
      red: Double(hex >> 16 & 0xFF) / 255, green: Double(hex >> 8 & 0xFF) / 255,
      blue: Double(hex & 0xFF) / 255)
  }
}
