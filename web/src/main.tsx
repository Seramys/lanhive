import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'
import { ErrorBoundary } from './components/ErrorBoundary'
import TrayMenu from './TrayMenu'
import SetupWizard from './SetupWizard'
import './styles.css'
import './tray.css'
import './setup.css'

// The desktop shell loads the same bundle in three places: the main window at
// "/", the tray card at "/?tray=1", and the installer wizard at
// "/?setup=install" (or "?setup=uninstall").
const params = new URLSearchParams(window.location.search)

function view() {
  if (params.has('setup')) return <SetupWizard />
  if (params.has('tray')) return <TrayMenu />
  return (
    <ErrorBoundary>
      <App />
    </ErrorBoundary>
  )
}

createRoot(document.getElementById('root')!).render(<StrictMode>{view()}</StrictMode>)
