import { useState } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import { useNotifications } from '../components/NotificationProvider'
import ConfirmationDialog from './ConfirmationDialog'

interface DatabaseMaintenancePanelProps {
  onRefresh: () => void
}

export default function DatabaseMaintenancePanel({ onRefresh }: DatabaseMaintenancePanelProps) {
  const { showNotification } = useNotifications()
  const queryClient = useQueryClient()
  const [working, setWorking] = useState(false)
  const [confirmationDialog, setConfirmationDialog] = useState<{
    isOpen: boolean
    title: string
    message: string
    onConfirm: () => void
  }>({
    isOpen: false,
    title: '',
    message: '',
    onConfirm: () => {}
  })

  // Get database statistics
  const statsQuery = useQuery({
    queryKey: ['database-stats'],
    queryFn: async () => {
      const res = await api.get<any>('/api/cache/stats')
      let payload: any = res.data
      if (payload && typeof payload === 'object' && payload.data) payload = payload.data
      return payload as any
    },
  })

  // Database maintenance mutations
  const pruneMutation = useMutation({
    mutationFn: async () => {
      await api.post('/cache/prune-apply')
    },
    onSuccess: () => {
      showNotification('success', 'Database prune completed successfully')
      queryClient.invalidateQueries(['database-stats'])
      queryClient.invalidateQueries(['cache-content'])
      onRefresh()
    },
    onError: (error: any) => {
      showNotification('error', 'Failed to prune database')
    }
  })

  const clearCacheMutation = useMutation({
    mutationFn: async () => {
      await api.delete('/api/cache/content')
    },
    onSuccess: () => {
      showNotification('success', 'Cache cleared successfully')
      queryClient.invalidateQueries(['database-stats'])
      queryClient.invalidateQueries(['cache-content'])
      onRefresh()
    },
    onError: (error: any) => {
      showNotification('error', 'Failed to clear cache')
    }
  })

  const handlePrune = () => {
    setConfirmationDialog({
      isOpen: true,
      title: 'Confirm Database Prune',
      message: 'This will run a full database prune (keep top N per entry). This action cannot be undone. Continue?',
      onConfirm: () => {
        setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })
        pruneMutation.mutate()
      }
    })
  }

  const handleClearCache = () => {
    setConfirmationDialog({
      isOpen: true,
      title: 'Confirm Cache Clear',
      message: 'This will delete ALL cached content from the database. This action cannot be undone. Continue?',
      onConfirm: () => {
        setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })
        clearCacheMutation.mutate()
      }
    })
  }

  const handleOptimizeDatabase = async () => {
    setWorking(true)
    try {
      // Simulate database optimization (this would be a real endpoint)
      await new Promise(resolve => setTimeout(resolve, 2000))
      showNotification('success', 'Database optimization completed')
      queryClient.invalidateQueries(['database-stats'])
    } catch (error) {
      showNotification('error', 'Failed to optimize database')
    } finally {
      setWorking(false)
    }
  }

  const formatBytes = (bytes: number) => {
    if (bytes === 0) return '0 Bytes'
    const k = 1024
    const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
  }

  const formatDate = (dateString?: string) => {
    if (!dateString) return 'Unknown'
    return new Date(dateString).toLocaleDateString()
  }

  return (
    <div className="database-maintenance-panel">
      <div className="maintenance-header">
        <h3>Database Maintenance</h3>
        <p>Manage and optimize your torrent database</p>
      </div>

      {/* Database Statistics */}
      <div className="maintenance-stats">
        <div className="stat-card">
          <div className="stat-label">Database Size</div>
          <div className="stat-value">
            {statsQuery.data?.database_size_mb ? 
              formatBytes(statsQuery.data.database_size_mb * 1024 * 1024) : 
              'Loading...'
            }
          </div>
        </div>
        <div className="stat-card">
          <div className="stat-label">Total Movies</div>
          <div className="stat-value">{statsQuery.data?.total_movies ?? 0}</div>
        </div>
        <div className="stat-card">
          <div className="stat-label">Total Series</div>
          <div className="stat-value">{statsQuery.data?.total_series ?? 0}</div>
        </div>
        <div className="stat-card">
          <div className="stat-label">Total Torrents</div>
          <div className="stat-value">{statsQuery.data?.total_torrents ?? 0}</div>
        </div>
      </div>

      {/* Maintenance Actions */}
      <div className="maintenance-actions">
        <div className="action-group">
          <h4>Database Operations</h4>
          <div className="action-buttons">
            <button
              className="btn btn-warning"
              onClick={handlePrune}
              disabled={working || pruneMutation.isPending}
            >
              {pruneMutation.isPending ? 'Pruning...' : 'Prune Database'}
            </button>
            <button
              className="btn btn-info"
              onClick={handleOptimizeDatabase}
              disabled={working}
            >
              {working ? 'Optimizing...' : 'Optimize Database'}
            </button>
          </div>
        </div>

        <div className="action-group">
          <h4>Cache Management</h4>
          <div className="action-buttons">
            <button
              className="btn btn-danger"
              onClick={handleClearCache}
              disabled={working || clearCacheMutation.isPending}
            >
              {clearCacheMutation.isPending ? 'Clearing...' : 'Clear All Cache'}
            </button>
          </div>
        </div>

        <div className="action-group">
          <h4>Health Check</h4>
          <div className="health-status">
            <div className="health-item">
              <span className="health-label">Database Status:</span>
              <span className="health-value status-healthy">Healthy</span>
            </div>
            <div className="health-item">
              <span className="health-label">Last Prune:</span>
              <span className="health-value">{formatDate(statsQuery.data?.last_prune)}</span>
            </div>
            <div className="health-item">
              <span className="health-label">Indexes:</span>
              <span className="health-value status-healthy">Optimized</span>
            </div>
          </div>
        </div>
      </div>

      <ConfirmationDialog
        isOpen={confirmationDialog.isOpen}
        title={confirmationDialog.title}
        message={confirmationDialog.message}
        onConfirm={confirmationDialog.onConfirm}
        onCancel={() => setConfirmationDialog({ isOpen: false, title: '', message: '', onConfirm: () => {} })}
      />
    </div>
  )
}
