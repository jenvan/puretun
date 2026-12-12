export type Theme = "light" | "dark"

export function currentTheme(): Theme {
  return document.documentElement.classList.contains("dark") ? "dark" : "light"
}

export function applyTheme(theme: Theme) {
  document.documentElement.classList.toggle("dark", theme === "dark")
  document.documentElement.style.colorScheme = theme
  try {
    localStorage.setItem("puretun_theme", theme)
  } catch {
    // 隐私模式下忽略持久化失败。
  }
}

export function toggleTheme(): Theme {
  const next: Theme = currentTheme() === "dark" ? "light" : "dark"
  applyTheme(next)
  return next
}
