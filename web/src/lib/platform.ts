/**
 * The backend reports Go's runtime.GOOS values ("windows", "darwin", "linux").
 * UI filters and device art speak product names ("Windows", "macOS", "Linux"),
 * so every OS comparison goes through this one mapping.
 */
export type DisplayOS = 'macOS' | 'Windows' | 'Linux'

export function displayOS(goos: string): 'macOS' | 'Windows' | 'Linux' | string {
  switch ((goos ?? '').toLowerCase()) {
    case 'windows':
      return 'Windows'
    case 'darwin':
      return 'macOS'
    case 'linux':
      return 'Linux'
    default:
      return goos
  }
}
