import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api'
import type { UpdateInfo, UpdateProgress } from './types'

/**
 * Shared self-update state.
 *
 * The header badge and the Settings → 关于 panel both show the same thing, so
 * the check, the download and its progress live in one hook rather than being
 * duplicated in two components. Every mounted copy polls the same server-side
 * download, so the two views stay in step.
 */
export type UpdatePhase = 'idle' | 'checking' | 'available' | 'downloading' | 'ready' | 'applying' | 'error'

export interface UpdateState {
  phase: UpdatePhase
  info: UpdateInfo | null
  progress: UpdateProgress | null
  error: string | null
  check: () => void
  download: () => void
  apply: () => void
}

export function useUpdate(autoCheck = true): UpdateState {
  const [phase, setPhase] = useState<UpdatePhase>('idle')
  const [info, setInfo] = useState<UpdateInfo | null>(null)
  const [progress, setProgress] = useState<UpdateProgress | null>(null)
  const [error, setError] = useState<string | null>(null)
  const pollRef = useRef<number | null>(null)

  const stopPolling = useCallback(() => {
    if (pollRef.current) {
      window.clearInterval(pollRef.current)
      pollRef.current = null
    }
  }, [])

  const check = useCallback(() => {
    setPhase('checking')
    setError(null)
    api
      .updateCheck()
      .then((r) => {
        setInfo(r)
        setPhase(r.available ? 'available' : 'idle')
      })
      .catch((e) => {
        setError(String(e?.message ?? e))
        setPhase('error')
      })
  }, [])

  const download = useCallback(() => {
    setPhase('downloading')
    setError(null)
    api
      .updateDownload()
      .then((p) => {
        setProgress(p)
        stopPolling()
        pollRef.current = window.setInterval(() => {
          api
            .updateProgress()
            .then((next) => {
              setProgress(next)
              if (next.error) {
                setError(next.error)
                setPhase('error')
                stopPolling()
              } else if (next.done) {
                setPhase('ready')
                stopPolling()
              }
            })
            .catch(() => {})
        }, 400)
      })
      .catch((e) => {
        setError(String(e?.message ?? e))
        setPhase('error')
      })
  }, [stopPolling])

  const apply = useCallback(() => {
    setPhase('applying')
    api.updateApply().catch((e) => {
      setError(String(e?.message ?? e))
      setPhase('error')
    })
  }, [])

  useEffect(() => {
    if (autoCheck) check()
    return stopPolling
  }, [autoCheck, check, stopPolling])

  return { phase, info, progress, error, check, download, apply }
}
