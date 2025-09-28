#!/usr/bin/env node

/**
 * Script to run both UIs simultaneously
 * Original UI on port 5173, New UI on port 5174
 */

import { spawn } from 'child_process';
import { fileURLToPath } from 'url';
import path from 'path';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

console.log('🚀 Starting both StreamX UIs...\n');

// Start original UI
console.log('📊 Starting Original UI (port 5173)...');
const originalUI = spawn('npm', ['run', 'dev'], {
  cwd: path.join(__dirname, 'web-ui'),
  stdio: 'inherit',
  shell: true
});

// Start new UI
console.log('✨ Starting New UI (port 5174)...');
const newUI = spawn('npm', ['run', 'dev'], {
  cwd: path.join(__dirname, 'web-ui-new'),
  stdio: 'inherit',
  shell: true
});

// Handle process termination
process.on('SIGINT', () => {
  console.log('\n🛑 Shutting down both UIs...');
  originalUI.kill();
  newUI.kill();
  process.exit(0);
});

originalUI.on('error', (err) => {
  console.error('❌ Original UI error:', err);
});

newUI.on('error', (err) => {
  console.error('❌ New UI error:', err);
});

console.log('\n✅ Both UIs are starting...');
console.log('📊 Original UI: http://localhost:5173');
console.log('✨ New UI: http://localhost:5174');
console.log('\nPress Ctrl+C to stop both servers.\n');

