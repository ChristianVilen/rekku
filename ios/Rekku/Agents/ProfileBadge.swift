import RekkuProtocol
import SwiftUI

struct ProfileBadge: View {
  let profile: Profile

  @ScaledMetric(relativeTo: .caption2) private var dotSize = 6.0

  var body: some View {
    let color = Color(chasmHex: profile.color) ?? Theme.accent
    HStack(spacing: 4) {
      Circle()
        .fill(color)
        .frame(width: dotSize, height: dotSize)
        .accessibilityHidden(true)
      Text(verbatim: profile.label)
        .font(.caption2.weight(.semibold))
        .foregroundStyle(Theme.strong)
    }
    .padding(.horizontal, 6)
    .padding(.vertical, 2)
    .background(color.opacity(0.16), in: .capsule)
    .overlay {
      Capsule()
        .strokeBorder(color.opacity(0.40), lineWidth: 0.75)
    }
    .fixedSize()
    .accessibilityElement(children: .ignore)
    .accessibilityLabel("Profile \(profile.label)")
  }
}

extension Color {
  fileprivate init?(chasmHex string: String) {
    let trimmed = string.trimmingCharacters(in: .whitespacesAndNewlines)
    let hex = trimmed.hasPrefix("#") ? String(trimmed.dropFirst()) : trimmed
    guard hex.count == 6, let value = UInt32(hex, radix: 16) else { return nil }
    self.init(
      red: Double(value >> 16 & 0xFF) / 255,
      green: Double(value >> 8 & 0xFF) / 255,
      blue: Double(value & 0xFF) / 255)
  }
}
