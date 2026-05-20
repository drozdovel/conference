import { createRoot } from 'react-dom/client'
import './index.css'
import App from './App'

// No StrictMode: it double-invokes effects in dev, which makes the LiveKit
// room connect/disconnect twice.
const root = document.getElementById('root')
if (!root) {
  throw new Error('#root element missing')
}
createRoot(root).render(<App />)
