import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { createRouter, createMemoryHistory } from 'vue-router'
import TDesign from 'tdesign-vue-next'
import 'tdesign-vue-next/es/style/index.css'
import BrowserPage from './ontology/BrowserPage.vue'
import { messages } from '../src/ontology/messages'

// No mocked render functions or component stubs. The source SFCs are compiled
// by Vite and rendered by Vue/TDesign in a fresh headless browser context.
const router = createRouter({ history: createMemoryHistory(), routes: [] })
createApp(BrowserPage).use(createPinia()).use(router).use(TDesign)
  .use(createI18n({ legacy: false, locale: 'en-US', messages })).mount('#app')
