// Keyboard shortcuts that work on Mac, Linux and Windows: the modifier is
// ⌘ on a Mac and Ctrl on the other systems.

/** isMac tells if the browser runs on macOS or iOS. */
export function isMac(nav: { platform?: string; userAgent: string } = navigator): boolean {
  return /Mac|iPhone|iPad/.test(`${nav.platform ?? ""} ${nav.userAgent}`);
}

/** modKey is the name of the modifier key, as the user sees it on the keyboard. */
export function modKey(mac = isMac()): string {
  return mac ? "⌘" : "Ctrl+";
}

/** isModKey tells if a key event is the modifier and key, for example ⌘K or Ctrl+K. */
export function isModKey(e: KeyboardEvent, key: string, mac = isMac()): boolean {
  const mod = mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  return mod && !e.altKey && e.key.toLowerCase() === key;
}
