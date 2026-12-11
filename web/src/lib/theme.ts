import { ref } from 'vue'

export type ThemeMode = 'light' | 'dark'

const STORAGE_KEY = 'trickle.theme'

export const themeMode = ref<ThemeMode>('light')

function readStored(): ThemeMode | null {
  try {
    const value = window.localStorage.getItem(STORAGE_KEY)
    return value === 'light' || value === 'dark' ? value : null
  } catch {
    // localStorage can throw in private modes / blocked storage; theme is not
    // important enough to break the app over.
    return null
  }
}

function store(mode: ThemeMode): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, mode)
  } catch {
    // Ignore: the toggle still works for the current session.
  }
}

function prefersDark(): boolean {
  return typeof window.matchMedia === 'function'
    ? window.matchMedia('(prefers-color-scheme: dark)').matches
    : false
}

let switchGeneration = 0

function apply(mode: ThemeMode): void {
  const root = document.documentElement
  // Suppress colour transitions while the tokens change. Otherwise every
  // control with a `background` transition animates from the old theme to the
  // new one for ~150ms, which reads as a grey flash on the dropdown triggers.
  root.classList.add('theme-switching')
  root.dataset.theme = mode
  root.style.colorScheme = mode
  // Force a style/layout flush so the new tokens paint in this frame.
  void root.offsetHeight

  if (typeof window.requestAnimationFrame !== 'function') {
    root.classList.remove('theme-switching')
    return
  }
  // Two frames: the first paints the new theme, the second drops the guard only
  // after that paint, so the transition can never animate the swap. Rapid
  // toggles bump the generation, so only the last switch removes the guard.
  const generation = ++switchGeneration
  window.requestAnimationFrame(() => {
    window.requestAnimationFrame(() => {
      if (generation === switchGeneration) root.classList.remove('theme-switching')
    })
  })
}

/** Resolves the initial mode (stored choice, else OS preference) and applies it. */
export function initTheme(): void {
  const mode = readStored() ?? (prefersDark() ? 'dark' : 'light')
  themeMode.value = mode
  apply(mode)

  if (typeof window.matchMedia !== 'function') return
  const media = window.matchMedia('(prefers-color-scheme: dark)')
  const onChange = (event: MediaQueryListEvent) => {
    // Only follow the OS while the user has not made an explicit choice.
    if (readStored()) return
    themeMode.value = event.matches ? 'dark' : 'light'
    apply(themeMode.value)
  }
  if (typeof media.addEventListener === 'function') media.addEventListener('change', onChange)
}

export function toggleTheme(): void {
  const next: ThemeMode = themeMode.value === 'dark' ? 'light' : 'dark'
  themeMode.value = next
  apply(next)
  store(next)
}
