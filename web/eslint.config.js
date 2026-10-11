import js from '@eslint/js';
import reactHooks from 'eslint-plugin-react-hooks';
import reactRefresh from 'eslint-plugin-react-refresh';
import globals from 'globals';
import tseslint from 'typescript-eslint';

export default tseslint.config(
  { ignores: ['dist', 'src/api/schema.d.ts'] },
  {
    files: ['**/*.{ts,tsx}'],
    extends: [js.configs.recommended, ...tseslint.configs.strictTypeChecked],
    languageOptions: {
      globals: globals.browser,
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    plugins: {
      'react-hooks': reactHooks,
      'react-refresh': reactRefresh,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      'react-refresh/only-export-components': ['error', { allowConstantExport: true }],
    },
  },
  // Money stays a decimal string. Only src/format formats numbers, only Amount formats money,
  // and only src/charts changes amounts into floating-point numbers to draw them (sections 10.3 and 13.9.3).
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: ['src/format/**', 'src/charts/**', 'src/components/Amount.tsx', 'src/**/*.test.{ts,tsx}'],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector: "NewExpression[callee.object.name='Intl'][callee.property.name='NumberFormat']",
          message: 'Format numbers with the helpers in src/format, and money with the Amount component.',
        },
        {
          selector: "CallExpression[callee.name='formatMoneyNumber']",
          message: 'Show money with the Amount component.',
        },
        {
          selector: "CallExpression[callee.name=/^(Number|parseFloat)$/]",
          message: 'Do not change amounts into floating-point numbers. Charts use chartNumber in src/charts.',
        },
        {
          selector: "CallExpression[callee.object.name='Number'][callee.property.name='parseFloat']",
          message: 'Do not change amounts into floating-point numbers. Charts use chartNumber in src/charts.',
        },
        {
          selector: "CallExpression[callee.property.name=/^(toFixed|toLocaleString)$/]",
          message: 'Format numbers with the helpers in src/format, and money with the Amount component.',
        },
      ],
    },
  },
  {
    files: ['**/*.js'],
    extends: [js.configs.recommended],
    languageOptions: { globals: globals.node },
  },
);
