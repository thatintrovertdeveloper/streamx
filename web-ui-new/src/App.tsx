import React, { useState } from 'react'
import { BrowserRouter as Router, Routes, Route, useLocation, useNavigate } from 'react-router-dom'
import { NotificationProvider } from './components/NotificationProvider'
import ErrorBoundary from './components/ErrorBoundary'
import TraktSearchTab from './pages/TraktSearchTab'
import DatabaseTab from './pages/DatabaseTab'
import SettingsTab from './pages/SettingsTab'
import ItemDetailsPage from './pages/ItemDetailsPage'

type TabType = 'trakt' | 'database' | 'settings'

function AppContent() {
  const location = useLocation()
  const navigate = useNavigate()
  
  // Determine active tab based on current route
  const getActiveTab = (): TabType => {
    if (location.pathname.startsWith('/details')) return 'trakt' // Default to trakt when viewing details
    if (location.pathname === '/database') return 'database'
    if (location.pathname === '/settings') return 'settings'
    return 'trakt'
  }
  
  const [activeTab, setActiveTab] = useState<TabType>(getActiveTab())

  const tabs = [
    { id: 'trakt' as TabType, label: 'Trakt Search', icon: '🔍', path: '/' },
    { id: 'database' as TabType, label: 'Database', icon: '🗄️', path: '/database' },
    { id: 'settings' as TabType, label: 'Settings', icon: '⚙️', path: '/settings' },
  ]

  const handleTabClick = (tab: typeof tabs[0]) => {
    setActiveTab(tab.id)
    navigate(tab.path)
  }

  // Update active tab when route changes
  React.useEffect(() => {
    setActiveTab(getActiveTab())
  }, [location.pathname])

  return (
    <div className="app-container">
      <header className="app-header">
        <div className="app-title">
          <img src={`${(import.meta as any).env?.BASE_URL || '/'}logo.svg`} alt="StreamX" style={{ width: 28, height: 28, marginRight: 8 }} />
          <h1>StreamX</h1>
          <span className="app-subtitle">Media Cache Management</span>
        </div>
        <nav className="tab-navigation">
          {tabs.map((tab) => (
            <button
              key={tab.id}
              className={`tab-button ${activeTab === tab.id ? 'active' : ''}`}
              onClick={() => handleTabClick(tab)}
            >
              <span className="tab-icon">{tab.icon}</span>
              <span className="tab-label">{tab.label}</span>
            </button>
          ))}
        </nav>
      </header>
      
      <main className="app-main">
        <div className="tab-content">
          <ErrorBoundary>
            <Routes>
              <Route path="/" element={<ErrorBoundary><TraktSearchTab /></ErrorBoundary>} />
              <Route path="/database" element={<ErrorBoundary><DatabaseTab /></ErrorBoundary>} />
              <Route path="/settings" element={<ErrorBoundary><SettingsTab /></ErrorBoundary>} />
              <Route path="/details" element={<ErrorBoundary><ItemDetailsPage /></ErrorBoundary>} />
            </Routes>
          </ErrorBoundary>
        </div>
      </main>
    </div>
  )
}

function App() {
  const rawBase: string = (import.meta as any).env?.BASE_URL || '/'
  const normalizedBase = rawBase.endsWith('/') ? rawBase.slice(0, -1) : rawBase
  return (
    <NotificationProvider>
      <Router basename={normalizedBase}>
        <AppContent />
      </Router>
    </NotificationProvider>
  )
}

export default App
