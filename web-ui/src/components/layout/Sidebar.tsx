import React from 'react'
import {
  Drawer,
  List,
  ListItem,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  Divider,
  Box,
  Typography,
  useMediaQuery,
  useTheme,
  Chip,
} from '@mui/material'
import {
  Dashboard as DashboardIcon,
  Memory as CacheIcon,
  Settings as SettingsIcon,
  Description as LogsIcon,
  Computer as SystemIcon,
  Refresh as RefreshIcon,
  Clear as ClearIcon,
} from '@mui/icons-material'
import { useLocation, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'

import { api } from '../../services/api'

interface SidebarProps {
  open: boolean
  onClose: () => void
}

const Sidebar: React.FC<SidebarProps> = ({ open, onClose }) => {
  const theme = useTheme()
  const isMobile = useMediaQuery(theme.breakpoints.down('md'))
  const location = useLocation()
  const navigate = useNavigate()

  // Fetch cache content for sidebar
  const { data: cacheData } = useQuery({
    queryKey: ['cache-content-sidebar'],
    queryFn: () => api.getCacheContent(),
    refetchInterval: 30000,
  })

  const menuItems = [
    {
      text: 'Dashboard',
      icon: <DashboardIcon />,
      path: '/dashboard',
    },
    {
      text: 'Cache Management',
      icon: <CacheIcon />,
      path: '/cache',
    },
    {
      text: 'Configuration',
      icon: <SettingsIcon />,
      path: '/config',
    },
    {
      text: 'Logs',
      icon: <LogsIcon />,
      path: '/logs',
    },
    {
      text: 'System',
      icon: <SystemIcon />,
      path: '/system',
    },
  ]

  const quickActions = [
    {
      text: 'Refresh Cache',
      icon: <RefreshIcon />,
      action: () => {
        // Quick cache refresh - we'll implement this later
        console.log('Quick cache refresh')
      },
    },
    {
      text: 'Clear All Cache',
      icon: <ClearIcon />,
      action: () => {
        // Quick cache clear - we'll implement this later
        console.log('Clear all cache')
      },
    },
  ]

  const handleNavigate = (path: string) => {
    navigate(path)
    if (isMobile) {
      onClose()
    }
  }

  const drawerWidth = 280

  const drawerContent = (
    <Box sx={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
      {/* Header */}
      <Box sx={{ p: 3, pb: 2 }}>
        <Typography variant="h6" color="primary">
          StreamX
        </Typography>
      </Box>

      <Divider />

      {/* Cache Stats */}
      {cacheData?.data?.content && (
        <Box sx={{ p: 2 }}>
          <Typography variant="body2" color="text.secondary" gutterBottom>
            {cacheData.data.content.length} series cached
          </Typography>
        </Box>
      )}

      <Divider />

      {/* Main Navigation */}
      <List sx={{ flex: 1, p: 0 }}>
        {menuItems.map((item) => (
          <ListItem key={item.path} disablePadding>
            <ListItemButton
              selected={location.pathname === item.path}
              onClick={() => handleNavigate(item.path)}
            >
              <ListItemIcon>
                {item.icon}
              </ListItemIcon>
              <ListItemText primary={item.text} />
            </ListItemButton>
          </ListItem>
        ))}
      </List>

      <Divider />

      {/* Quick Actions */}
      <List sx={{ p: 0 }}>
        {quickActions.map((action) => (
          <ListItem key={action.text} disablePadding>
            <ListItemButton onClick={action.action}>
              <ListItemIcon>
                {action.icon}
              </ListItemIcon>
              <ListItemText primary={action.text} />
            </ListItemButton>
          </ListItem>
        ))}
      </List>
    </Box>
  )

  return (
    <Drawer
      variant={isMobile ? 'temporary' : 'persistent'}
      open={open}
      onClose={onClose}
      sx={{
        width: drawerWidth,
        flexShrink: 0,
        '& .MuiDrawer-paper': {
          width: drawerWidth,
          boxSizing: 'border-box',
          borderRight: `1px solid ${theme.palette.divider}`,
        },
      }}
      ModalProps={{
        keepMounted: true, // Better open performance on mobile
      }}
    >
      {drawerContent}
    </Drawer>
  )
}

export default Sidebar
