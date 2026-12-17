/**
 * Inline SVG icon set. The reference design used Google's Material Symbols
 * font, but a self-hosted product must not depend on a CDN at runtime, so the
 * same visual language is redrawn as a consistent 24×24 stroke set.
 */

const PATHS: Record<string, React.ReactNode> = {
  hub: (
    <>
      <circle cx="12" cy="12" r="3.2" />
      <circle cx="12" cy="4" r="1.8" />
      <circle cx="12" cy="20" r="1.8" />
      <circle cx="4.5" cy="8" r="1.8" />
      <circle cx="19.5" cy="8" r="1.8" />
      <path d="M12 5.8v3M12 15.2v3M6 9.2l3.4 1.6M18 9.2l-3.4 1.6" />
    </>
  ),
  devices: (
    <>
      <rect x="2.5" y="5" width="13" height="9.5" rx="1.5" />
      <path d="M6 18h6M9 14.5V18" />
      <rect x="16.5" y="9" width="5" height="10" rx="1.5" />
    </>
  ),
  layers: (
    <>
      <path d="M12 3.5 3 8l9 4.5L21 8z" />
      <path d="M3 12.5 12 17l9-4.5" />
      <path d="M3 16.8 12 21.3l9-4.5" />
    </>
  ),
  route: (
    <>
      <circle cx="5.5" cy="18.5" r="2.2" />
      <circle cx="18.5" cy="5.5" r="2.2" />
      <path d="M8 18.5h5.5a4 4 0 0 0 0-8h-3a4 4 0 0 1 0-8" />
    </>
  ),
  bolt: <path d="M13.5 3 5 13.5h5.5L10 21l8.5-10.5H13z" />,
  deployed_code: (
    <>
      <path d="M12 2.8 3.5 7v10L12 21.2 20.5 17V7z" />
      <path d="M9.2 10.2 7.4 12l1.8 1.8M14.8 10.2l1.8 1.8-1.8 1.8" />
    </>
  ),
  smart_toy: (
    <>
      <rect x="4" y="7" width="16" height="12" rx="3" />
      <path d="M12 3.5V7" />
      <circle cx="9" cy="13" r="1.3" fill="currentColor" stroke="none" />
      <circle cx="15" cy="13" r="1.3" fill="currentColor" stroke="none" />
      <path d="M2.5 12v3M21.5 12v3" />
    </>
  ),
  check_circle: (
    <>
      <circle cx="12" cy="12" r="9" />
      <path d="m8 12.2 2.6 2.6L16 9.6" />
    </>
  ),
  warning: (
    <>
      <path d="M12 3.6 2.8 19.4h18.4z" />
      <path d="M12 9.5v4.4" />
      <circle cx="12" cy="16.6" r="0.9" fill="currentColor" stroke="none" />
    </>
  ),
  radio_button_unchecked: <circle cx="12" cy="12" r="7.5" />,
  power_settings_new: (
    <>
      <path d="M12 3.5v8" />
      <path d="M7.2 6.4a7.5 7.5 0 1 0 9.6 0" />
    </>
  ),
  search: (
    <>
      <circle cx="11" cy="11" r="6.5" />
      <path d="m16 16 4 4" />
    </>
  ),
  close: <path d="m6 6 12 12M18 6 6 18" />,
  compress: (
    <>
      <path d="M9 3.5v5.5H3.5M15 3.5V9h5.5M9 20.5V15H3.5M15 20.5V15h5.5" />
    </>
  ),
  memory: (
    <>
      <rect x="6.5" y="6.5" width="11" height="11" rx="1.5" />
      <path d="M10 3.5V6M14 3.5V6M10 18v2.5M14 18v2.5M3.5 10H6M3.5 14H6M18 10h2.5M18 14h2.5" />
    </>
  ),
  swap_vert: (
    <>
      <path d="M8 3.5v17M8 20.5 4.8 17M8 20.5 11.2 17" />
      <path d="M16 20.5v-17M16 3.5 12.8 7M16 3.5 19.2 7" />
    </>
  ),
  hard_drive: (
    <>
      <path d="M3 13.5h18M3 13.5 6 5h12l3 8.5V18a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18z" />
      <circle cx="7" cy="16.2" r="0.9" fill="currentColor" stroke="none" />
      <path d="M11 16.2h6" />
    </>
  ),
  account_tree: (
    <>
      <rect x="8.5" y="2.8" width="7" height="4.6" rx="1" />
      <rect x="2.5" y="16.6" width="6" height="4.6" rx="1" />
      <rect x="15.5" y="16.6" width="6" height="4.6" rx="1" />
      <path d="M12 7.4v4.6M5.5 16.6V12h13v4.6" />
    </>
  ),
  visibility: (
    <>
      <path d="M2.5 12S6 5.8 12 5.8 21.5 12 21.5 12 18 18.2 12 18.2 2.5 12 2.5 12Z" />
      <circle cx="12" cy="12" r="3" />
    </>
  ),
  play_arrow: <path d="M8 5.5 18 12 8 18.5z" />,
  add_device: (
    <>
      <rect x="3" y="6" width="11" height="8" rx="1.5" />
      <path d="M7 17.5h5M9 14v3.5" />
      <path d="M17 5v6M14 8h6" />
    </>
  ),
  tune: (
    <>
      <path d="M3.5 7h10M17.5 7h3M3.5 17h3M10.5 17h10" />
      <circle cx="15.5" cy="7" r="2.2" />
      <circle cx="8.5" cy="17" r="2.2" />
    </>
  ),
  queue: (
    <>
      <path d="M3.5 6.5h17M3.5 12h17M3.5 17.5h11" />
    </>
  ),
  view_sidebar: (
    <>
      <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
      <path d="M15 4.5v15" />
    </>
  ),
  settings: (
    <>
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.7 1.7 0 0 0 .34 1.87l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.87-.34 1.7 1.7 0 0 0-1.03 1.56V21a2 2 0 1 1-4 0v-.09A1.7 1.7 0 0 0 8.9 19.3a1.7 1.7 0 0 0-1.87.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.7 1.7 0 0 0 .34-1.87 1.7 1.7 0 0 0-1.56-1.03H3a2 2 0 1 1 0-4h.09A1.7 1.7 0 0 0 4.7 8.9a1.7 1.7 0 0 0-.34-1.87l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.7 1.7 0 0 0 1.87.34H9.1a1.7 1.7 0 0 0 1.03-1.56V3a2 2 0 1 1 4 0v.09a1.7 1.7 0 0 0 1.03 1.56 1.7 1.7 0 0 0 1.87-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.7 1.7 0 0 0-.34 1.87V9.1a1.7 1.7 0 0 0 1.56 1.03H21a2 2 0 1 1 0 4h-.09a1.7 1.7 0 0 0-1.56 1.03z" />
    </>
  ),
}

interface Props {
  name: string
  size?: number
  className?: string
  style?: React.CSSProperties
}

export function Icon({ name, size = 18, className, style }: Props) {
  const path = PATHS[name] ?? PATHS.radio_button_unchecked
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.7}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
      aria-hidden="true"
      style={{ display: 'inline-block', flexShrink: 0, ...style }}
    >
      {path}
    </svg>
  )
}
