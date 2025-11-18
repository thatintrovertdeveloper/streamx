import React from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import ItemDetailsPage from '../pages/ItemDetailsPage'
import './ItemDetailsModal.css'

const ItemDetailsModal: React.FC = () => {
  const navigate = useNavigate()
  const [searchParams] = useSearchParams()
  
  // Check if modal should be open (has details params)
  const isOpen = searchParams.has('title') && searchParams.has('imdbId') && searchParams.has('type')
  
  if (!isOpen) return null
  
  const handleClose = () => {
    // Remove only the details-related params, keep other params
    const newParams = new URLSearchParams(searchParams)
    newParams.delete('title')
    newParams.delete('imdbId')
    newParams.delete('type')
    newParams.delete('tmdbId')
    newParams.delete('poster')
    newParams.delete('mode')
    newParams.delete('cacheKey')
    
    const newSearch = newParams.toString()
    navigate(`${window.location.pathname}${newSearch ? `?${newSearch}` : ''}`, { replace: true })
  }
  
  const handleBackdropClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (e.target === e.currentTarget) {
      handleClose()
    }
  }
  
  return (
    <div className="item-details-modal-overlay" onClick={handleBackdropClick}>
      <div className="item-details-modal-container" onClick={(e) => e.stopPropagation()}>
        <div className="item-details-modal-content">
          <ItemDetailsPage />
        </div>
      </div>
    </div>
  )
}

export default ItemDetailsModal

