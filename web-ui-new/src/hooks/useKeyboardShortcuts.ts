import { useEffect } from 'react'

interface KeyboardShortcuts {
  'ctrl+k'?: () => void
  'escape'?: () => void
  'ctrl+/'?: () => void
}

export function useKeyboardShortcuts(shortcuts: KeyboardShortcuts) {
  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      // Check if user is typing in an input, textarea, or contenteditable
      const target = event.target as HTMLElement
      if (
        target.tagName === 'INPUT' ||
        target.tagName === 'TEXTAREA' ||
        target.isContentEditable
      ) {
        // Allow Escape to work even when typing
        if (event.key === 'Escape' && shortcuts['escape']) {
          event.preventDefault()
          shortcuts['escape']()
        }
        return
      }

      // Ctrl+K or Cmd+K for search
      if ((event.ctrlKey || event.metaKey) && event.key === 'k') {
        event.preventDefault()
        shortcuts['ctrl+k']?.()
        return
      }

      // Escape key
      if (event.key === 'Escape') {
        event.preventDefault()
        shortcuts['escape']?.()
        return
      }

      // Ctrl+/ or Cmd+/ for help
      if ((event.ctrlKey || event.metaKey) && event.key === '/') {
        event.preventDefault()
        shortcuts['ctrl+/']?.()
        return
      }
    }

    window.addEventListener('keydown', handleKeyDown)
    return () => {
      window.removeEventListener('keydown', handleKeyDown)
    }
  }, [shortcuts])
}







