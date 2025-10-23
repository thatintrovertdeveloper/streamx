# InfoHash Reset Issue - Debugging Guide

## Issue Description
InfoHash data is being reset/lost after refresh operations, even though the backend deletion appears to work correctly.

## Debugging Steps

### 1. Check Backend Logs
Look for these log messages to understand what's happening:

```bash
# Check for InfoHash preservation during deletion
grep "InfoHash preservation" logs/app.log

# Check for InfoHash extraction during refresh
grep "Found InfoHash for torrent" logs/app.log
grep "No InfoHash found for torrent" logs/app.log

# Check torrent data structure
grep "Torrent field contents" logs/app.log
```

### 2. Test the API Endpoints Directly

#### Test torrent retrieval:
```bash
# Get torrents for a specific cache item
curl "http://localhost:8080/api/cache/item/{cache_key}/torrents" | jq '.data.torrents[0]'

# Check if InfoHash is present in the response
curl "http://localhost:8080/api/cache/item/{cache_key}/torrents" | jq '.data.torrents[0].infoHash'
```

#### Test deletion:
```bash
# Delete a torrent (replace with actual values)
curl -X DELETE "http://localhost:8080/api/cache/item/{cache_key}/torrent?infoHash={infoHash}"

# Check the response for updated torrents
curl -X DELETE "http://localhost:8080/api/cache/item/{cache_key}/torrent?infoHash={infoHash}" | jq '.data.updated_torrents[0].infoHash'
```

### 3. Frontend Debugging

#### Check browser console:
1. Open browser developer tools
2. Go to Console tab
3. Perform the following actions and check for errors:
   - Fetch InfoHash for torrents
   - Delete a torrent
   - Refresh the torrent list

#### Check network requests:
1. Go to Network tab in developer tools
2. Look for the torrent deletion request
3. Check the response data for `updated_torrents`
4. Look for the refresh request after deletion
5. Compare the InfoHash values in both responses

### 4. Database Inspection

#### Check raw torrent data in database:
```sql
-- Connect to the SQLite database
sqlite3 streamx-cache/primary/streamx.db

-- Check the raw torrent data for a specific cache key
SELECT cache_key, torrents FROM torrent_cache WHERE cache_key = 'your_cache_key_here';

-- The torrents column contains JSON data - you can inspect it to see if InfoHash is present
```

### 5. Common Issues to Check

#### Issue 1: Data Structure Mismatch
- The InfoHash might be stored in a different field than expected
- Check if the field name is `infoHash`, `infohash`, or `info_hash`

#### Issue 2: JSON Serialization/Deserialization
- The InfoHash might be lost during JSON marshaling/unmarshaling
- Check if the data type is correct (string vs other types)

#### Issue 3: Frontend State Management
- The frontend might be using stale data
- Check if the refresh is actually calling the API
- Verify that the response data is being used correctly

#### Issue 4: Cache Issues
- Browser or server-side caching might be serving stale data
- Check if cache-busting parameters are working
- Verify that the API is returning fresh data

### 6. Expected Behavior

#### Before Deletion:
- All torrents should have InfoHash data (if fetched)
- InfoHash should be visible in the UI

#### During Deletion:
- Backend should preserve InfoHash for remaining torrents
- Logs should show "InfoHash preservation: X/Y remaining torrents have InfoHash"

#### After Deletion:
- Remaining torrents should still have InfoHash data
- UI should show the same InfoHash values as before deletion

### 7. Troubleshooting Commands

#### Check if the issue is in the backend:
```bash
# Enable debug logging
export LOG_LEVEL=debug

# Restart the application
./server.exe

# Perform the deletion and check logs
tail -f logs/app.log | grep -i infohash
```

#### Check if the issue is in the frontend:
```bash
# Build and run the frontend in development mode
cd web-ui-new
npm run dev

# Check browser console for errors
# Check network requests for API calls
```

### 8. Quick Fix Test

If the issue persists, try this quick test:

1. **Fetch InfoHash** for all torrents
2. **Note the InfoHash values** in the UI
3. **Delete one torrent** (not the first one)
4. **Check if remaining torrents still show InfoHash**
5. **Refresh the page** and check again

This will help identify if the issue is:
- During deletion (InfoHash lost immediately)
- During refresh (InfoHash lost after refresh)
- During page reload (InfoHash lost after full reload)

## Next Steps

Based on the debugging results:

1. **If InfoHash is lost during deletion**: Check the backend deletion logic
2. **If InfoHash is lost during refresh**: Check the API response formatting
3. **If InfoHash is lost after page reload**: Check the database storage
4. **If InfoHash is present in API but not in UI**: Check the frontend data mapping

## Contact

If the issue persists after following this guide, provide:
1. Backend logs showing the deletion and refresh operations
2. API response data from the deletion and refresh requests
3. Browser console errors (if any)
4. Database query results showing the raw torrent data


