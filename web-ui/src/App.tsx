// @ts-nocheck
import React, { Suspense } from 'react'
import { Routes, Route, Navigate, Link, useLocation } from 'react-router-dom'
import { NotificationProvider } from './components/NotificationProvider'

const Dashboard = React.lazy(() => import('./pages/Dashboard'))
const SeriesDetails = React.lazy(() => import('./pages/SeriesDetails'))
const MovieDetails = React.lazy(() => import('./pages/MovieDetails'))
const Settings = React.lazy(() => import('./pages/Settings'))

function TopNav() {
  const location = useLocation()
  const isActive = (path: string) => (location.pathname.startsWith(path) ? 'active' : '')
  return (
    <div className="header">
      <div className="container header-inner">
        <div style={{ fontWeight: 600 }}>StreamX</div>
        <nav className="nav">
          <Link className={isActive('/dashboard')} to="/dashboard">Dashboard</Link>
          <Link className={isActive('/settings')} to="/settings" style={{ marginLeft: 12 }}>Settings</Link>
        </nav>
      </div>
    </div>
  )
}

function App() {
  return (
    <NotificationProvider>
      <TopNav />
      <div className="container" style={{ paddingTop: 24 }}>
        <Suspense fallback={<div>Loading…</div>}>
          <Routes>
            <Route path="/" element={<Navigate to="/dashboard" replace />} />
            <Route path="/dashboard" element={<Dashboard />} />
            <Route path="/series/:groupKey" element={<SeriesDetails />} />
            <Route path="/movies/:groupKey" element={<MovieDetails />} />
            <Route path="/settings" element={<Settings />} />
            <Route path="*" element={<Navigate to="/dashboard" replace />} />
          </Routes>
        </Suspense>
      </div>
    </NotificationProvider>
  )
}

export default App
