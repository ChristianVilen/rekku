extension String {
  /// The text with a mark such as `⟨U+202E⟩` in place of each invisible character. Such a character
  /// can change the direction of a command or hide a part of it, so that the owner allows something
  /// else than they read. Emoji and scripts that need such characters stay as they are.
  var showingHiddenCharacters: String {
    guard unicodeScalars.contains(where: \.isHidden) else { return self }
    var result = ""
    for character in self {
      if character == "\r\n" || !character.unicodeScalars.contains(where: \.isHidden) {
        result.append(character)
      } else {
        result += character.showingHiddenScalars
      }
    }
    return result
  }
}

extension Character {
  fileprivate var showingHiddenScalars: String {
    let scalars = Array(unicodeScalars)
    var result = String.UnicodeScalarView()
    for (index, scalar) in scalars.enumerated() {
      if scalar.isHidden, !Self.isNormal(at: index, in: scalars) {
        let code = String(scalar.value, radix: 16, uppercase: true)
        let zeros = String(repeating: "0", count: max(4 - code.count, 0))
        result += "⟨U+\(zeros)\(code)⟩".unicodeScalars
      } else {
        result.append(scalar)
      }
    }
    return String(result)
  }

  /// `true` when a text needs the hidden scalar to look right.
  private static func isNormal(at index: Int, in scalars: [Unicode.Scalar]) -> Bool {
    guard index > 0, let base = scalars.first else { return false }
    let previous = scalars[index - 1]
    let isEmoji = base.properties.isEmoji && (!base.isASCII || scalars.last == "\u{20E3}")
    switch scalars[index].value {
    case 0xFE0E...0xFE0F where isEmoji:
      return !previous.isHidden
    case 0xFE00...0xFE0F, 0xE0100...0xE01EF:
      return base.properties.isIdeographic && !previous.isHidden
    case 0x200D where isEmoji:
      // An emoji can have U+FE0F before the joiner.
      return (!previous.isHidden || previous == "\u{FE0F}") && index + 1 < scalars.count
        && scalars[index + 1].properties.isEmoji
    case 0x200C, 0x200D:
      return base.joinsLetters && !previous.isHidden
    default:
      return isFlag(scalars)
    }
  }

  /// `true` for the flag of a part of a country, for example Scotland: a black flag, up to six
  /// letters as tags, and the end tag.
  private static func isFlag(_ scalars: [Unicode.Scalar]) -> Bool {
    guard scalars.first?.value == 0x1F3F4, (4...8).contains(scalars.count),
      scalars.last?.value == 0xE007F
    else { return false }
    return scalars.dropFirst().dropLast().allSatisfy {
      (0xE0030...0xE0039).contains($0.value) || (0xE0061...0xE007A).contains($0.value)
    }
  }
}

extension Unicode.Scalar {
  fileprivate var isHidden: Bool {
    if self == "\n" || self == "\t" { return false }
    if properties.isDefaultIgnorableCodePoint { return true }
    switch properties.generalCategory {
    case .control, .lineSeparator, .paragraphSeparator: return true
    // Not all format characters are invisible: some are signs around Arabic numbers.
    case .format: return (0xFFF9...0xFFFB).contains(value)
    default: return false
    }
  }

  /// `true` for a letter of a script in which joiners change the form of the letters, from Arabic to
  /// Myanmar, and Khmer and Mongolian.
  fileprivate var joinsLetters: Bool {
    properties.isAlphabetic
      && ((0x0600...0x109F).contains(value) || (0x1780...0x18AF).contains(value))
  }
}
