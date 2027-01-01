import DefaultTheme from 'vitepress/theme'
import type { Theme } from 'vitepress'
import Layout from './Layout.vue'
import { usePlatformTabs } from './platformTabs'
import './style.css'

export default {
  extends: DefaultTheme,
  Layout,
  setup: usePlatformTabs
} satisfies Theme
