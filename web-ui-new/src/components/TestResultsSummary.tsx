import React from 'react'

interface TestResultsSummaryProps {
  results: {
    passed: number
    failed: number
    total: number
  }
  issues: string[]
  recommendations: string[]
}

export default function TestResultsSummary({ results, issues, recommendations }: TestResultsSummaryProps) {
  const successRate = results.total > 0 ? Math.round((results.passed / results.total) * 100) : 0

  return (
    <div className="test-results-summary">
      <div className="summary-header">
        <h3>Test Results Summary</h3>
        <div className="summary-stats">
          <div className="stat-card">
            <div className="stat-value">{results.passed}</div>
            <div className="stat-label">Passed</div>
          </div>
          <div className="stat-card">
            <div className="stat-value">{results.failed}</div>
            <div className="stat-label">Failed</div>
          </div>
          <div className="stat-card">
            <div className="stat-value">{results.total}</div>
            <div className="stat-label">Total</div>
          </div>
          <div className="stat-card">
            <div className="stat-value">{successRate}%</div>
            <div className="stat-label">Success Rate</div>
          </div>
        </div>
      </div>

      {issues.length > 0 && (
        <div className="issues-section">
          <h4>Issues Found</h4>
          <ul className="issues-list">
            {issues.map((issue, index) => (
              <li key={index} className="issue-item">
                <span className="issue-icon">⚠️</span>
                <span className="issue-text">{issue}</span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {recommendations.length > 0 && (
        <div className="recommendations-section">
          <h4>Recommendations</h4>
          <ul className="recommendations-list">
            {recommendations.map((recommendation, index) => (
              <li key={index} className="recommendation-item">
                <span className="recommendation-icon">💡</span>
                <span className="recommendation-text">{recommendation}</span>
              </li>
            ))}
          </ul>
        </div>
      )}

      <div className="next-steps">
        <h4>Next Steps</h4>
        <div className="steps-grid">
          <div className="step-card">
            <div className="step-number">1</div>
            <div className="step-content">
              <h5>Fix Critical Issues</h5>
              <p>Address any 404 errors and data structure mismatches</p>
            </div>
          </div>
          <div className="step-card">
            <div className="step-number">2</div>
            <div className="step-content">
              <h5>Validate API Responses</h5>
              <p>Ensure all endpoints return expected data structures</p>
            </div>
          </div>
          <div className="step-card">
            <div className="step-number">3</div>
            <div className="step-content">
              <h5>Test UI Components</h5>
              <p>Verify all UI components work with real data</p>
            </div>
          </div>
          <div className="step-card">
            <div className="step-number">4</div>
            <div className="step-content">
              <h5>Performance Optimization</h5>
              <p>Optimize slow endpoints and improve response times</p>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

