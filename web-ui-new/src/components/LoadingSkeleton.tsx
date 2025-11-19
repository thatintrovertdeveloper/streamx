import React from 'react'

interface LoadingSkeletonProps {
  type?: 'card' | 'table' | 'text' | 'grid'
  count?: number
  className?: string
}

export default function LoadingSkeleton({ type = 'card', count = 1, className = '' }: LoadingSkeletonProps) {
  const baseStyle: React.CSSProperties = {
    backgroundColor: '#1f2937',
    borderRadius: '4px',
    animation: 'pulse 2s cubic-bezier(0.4, 0, 0.6, 1) infinite',
  }

  const cardStyle: React.CSSProperties = {
    ...baseStyle,
    height: '200px',
    width: '100%',
    marginBottom: '16px',
  }

  const tableRowStyle: React.CSSProperties = {
    ...baseStyle,
    height: '48px',
    width: '100%',
    marginBottom: '8px',
  }

  const textStyle: React.CSSProperties = {
    ...baseStyle,
    height: '16px',
    width: '100%',
    marginBottom: '8px',
  }

  const gridItemStyle: React.CSSProperties = {
    ...baseStyle,
    height: '300px',
    width: '100%',
  }

  const getStyle = () => {
    switch (type) {
      case 'table':
        return tableRowStyle
      case 'text':
        return textStyle
      case 'grid':
        return gridItemStyle
      default:
        return cardStyle
    }
  }

  if (type === 'grid') {
    return (
      <div className={`loading-skeleton-grid ${className}`} style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(200px, 1fr))', gap: '16px' }}>
        {Array.from({ length: count }).map((_, i) => (
          <div key={i} style={gridItemStyle} />
        ))}
      </div>
    )
  }

  return (
    <div className={`loading-skeleton ${className}`}>
      {Array.from({ length: count }).map((_, i) => (
        <div key={i} style={getStyle()} />
      ))}
    </div>
  )
}








