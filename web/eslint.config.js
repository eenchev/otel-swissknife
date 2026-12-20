// ESLint flat config for the Preact + TypeScript UI. `npm run lint` runs it
// and CI fails on any warning (--max-warnings=0), so the rules hold from the
// first component. The complexity limits mirror the Go side (.golangci.yml).
//
// devDependencies this needs: eslint, @eslint/js, typescript-eslint,
// eslint-plugin-react-hooks, eslint-plugin-sonarjs, eslint-config-prettier,
// globals.
import js from "@eslint/js";
import prettier from "eslint-config-prettier";
import reactHooks from "eslint-plugin-react-hooks";
import sonarjs from "eslint-plugin-sonarjs";
import globals from "globals";
import tseslint from "typescript-eslint";

export default tseslint.config(
  { ignores: ["dist/", "node_modules/", "coverage/", "playwright-report/", "src/lib/api.gen.ts"] },
  js.configs.recommended,
  ...tseslint.configs.strictTypeChecked,
  ...tseslint.configs.stylisticTypeChecked,
  {
    languageOptions: {
      globals: globals.browser,
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    plugins: {
      "react-hooks": reactHooks,
      sonarjs,
    },
    rules: {
      // Preact hooks follow the same rules as React's.
      ...reactHooks.configs.recommended.rules,

      // Complexity and size.
      complexity: ["error", 15],
      "sonarjs/cognitive-complexity": ["error", 30],
      "max-depth": ["error", 4],
      "max-nested-callbacks": ["error", 3],
      "max-params": ["error", 4],
      "max-lines-per-function": ["error", { max: 80, skipBlankLines: true, skipComments: true }],
      "max-lines": ["error", { max: 400, skipBlankLines: true, skipComments: true }],

      // Correctness and style.
      eqeqeq: ["error", "always"],
      "no-console": ["error", { allow: ["warn", "error"] }],
      "prefer-const": "error",
      "no-var": "error",
      curly: ["error", "all"],
      "@typescript-eslint/no-explicit-any": "error",
      "@typescript-eslint/explicit-module-boundary-types": "error",
      "@typescript-eslint/consistent-type-imports": "error",
      "@typescript-eslint/no-floating-promises": "error",
      "@typescript-eslint/switch-exhaustiveness-check": "error",
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],
    },
  },
  {
    // Tests are long and nested by nature; keep correctness rules.
    files: ["**/*.test.ts", "**/*.test.tsx", "e2e/**"],
    rules: {
      "max-lines-per-function": "off",
      "max-nested-callbacks": "off",
      "max-lines": "off",
      "sonarjs/cognitive-complexity": "off",
    },
  },
  {
    files: ["*.config.js", "*.config.ts"],
    languageOptions: { globals: globals.node },
    ...tseslint.configs.disableTypeChecked,
  },
  // Last: turns off every rule that would fight Prettier's formatting.
  prettier,
);
