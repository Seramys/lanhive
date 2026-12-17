import { Component, type ErrorInfo, type ReactNode } from 'react'

interface Props {
  children: ReactNode
}

interface State {
  error: Error | null
}

/** Catches render-time crashes in one place instead of leaving a blank page. */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null }

  static getDerivedStateFromError(error: unknown): State {
    return { error: error instanceof Error ? error : new Error(String(error)) }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('Lanhive UI crashed:', error, info.componentStack)
  }

  render() {
    if (this.state.error) {
      return (
        <div
          style={{
            height: '100vh',
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            justifyContent: 'center',
            gap: 12,
            padding: 24,
            textAlign: 'center',
            fontFamily: 'system-ui, sans-serif',
            color: '#0f172a',
          }}
        >
          <h1 style={{ margin: 0, fontSize: 20, fontWeight: 600 }}>界面遇到问题</h1>
          <p style={{ margin: 0, fontSize: 13, color: '#475569', maxWidth: 520, lineHeight: '20px' }}>
            页面渲染时发生错误。可以重新加载；如果反复出现，请查看日志并向开发者反馈。
          </p>
          <code style={{ fontSize: 11, color: '#93000a', maxWidth: 620, overflowWrap: 'anywhere' }}>
            {this.state.error.message}
          </code>
          <button
            onClick={() => window.location.reload()}
            style={{
              padding: '8px 18px',
              borderRadius: 999,
              background: '#004ac6',
              color: '#fff',
              fontSize: 12,
              fontWeight: 500,
              border: 'none',
              cursor: 'pointer',
            }}
          >
            重新加载
          </button>
        </div>
      )
    }
    return this.props.children
  }
}
