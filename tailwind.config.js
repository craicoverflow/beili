/** @type {import('tailwindcss').Config} */
const rgb = (name) => `rgb(var(${name}) / <alpha-value>)`;

module.exports = {
  darkMode: 'media',
  content: [
    './internal/templates/**/*.templ',
    './internal/templates/**/*_templ.go',
    './internal/templates/meals/cook.go',
    './static/app.js',
  ],
  theme: {
    extend: {
      colors: {
        surface: 'var(--color-surface)',
        'surface-2': 'var(--color-surface-2)',
        'surface-3': 'var(--color-surface-3)',
        'ui-text': 'var(--ui-text)',
        'ui-subtext': 'var(--ui-subtext)',
        'ui-muted': 'var(--ui-muted)',
        'ui-dim': 'var(--ui-dim)',
        'ui-border': 'var(--ui-border)',
        'ui-border-medium': 'var(--ui-border-medium)',
        'ui-border-strong': 'var(--ui-border-strong)',
        // accent is a fill that white text is readable on. Accent-coloured text
        // needs its own shade (see textColor), or it is too dark in dark mode.
        accent: rgb('--accent'),
        'accent-hover': rgb('--accent-hover'),
        good: 'var(--good)',
        bad: 'var(--bad)',
        star: 'var(--star)',
      },
      textColor: { accent: rgb('--accent-ink') },
      fontFamily: {
        // SF Rounded on Apple devices, the system font elsewhere.
        display: ['ui-rounded', '"SF Pro Rounded"', 'system-ui', 'Roboto', '"Segoe UI"', 'sans-serif'],
      },
      boxShadow: {
        card: 'var(--shadow-card)',
        float: 'var(--shadow-float)',
      },
    },
  },
  plugins: [],
}
