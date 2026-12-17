import { createContext, useContext } from 'react'
import type { Messages } from './i18n'

/** The message table for the active language. */
export const I18nContext = createContext<Messages | null>(null)

/** useT returns the active message table. Every component that renders text
 *  calls this instead of hard-coding a string, so switching language is a
 *  re-render rather than a reload. */
export function useT(): Messages {
  const t = useContext(I18nContext)
  if (!t) throw new Error('useT must be used inside I18nContext.Provider')
  return t
}
