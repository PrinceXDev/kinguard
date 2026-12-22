import { defineConfig, globalIgnores } from "eslint/config";
import nextVitals from "eslint-config-next/core-web-vitals";
import nextTs from "eslint-config-next/typescript";

const eslintConfig = defineConfig([
  ...nextVitals,
  ...nextTs,
  // House style: arrow functions, not `function` declarations. Object methods that rely on
  // a bound `this` (e.g. marked renderers) are method shorthand and are not affected.
  {
    rules: {
      "func-style": ["error", "expression"],
      "prefer-arrow-callback": "error",
      // No inline CSS. Use Tailwind classes; for values only known at runtime
      // use cssVars() from src/lib/cssVars.ts with a class like w-(--w).
      "no-restricted-syntax": [
        "error",
        { selector: "JSXAttribute[name.name='style']", message: "No inline styles: use Tailwind classes, or cssVars() for runtime values." },
        { selector: "JSXOpeningElement[name.name='style']", message: "No <style> tags: use Tailwind classes or src/app/*.css." },
        { selector: "AssignmentExpression[left.object.property.name='style']", message: "Don't write to element.style: toggle a class, or use cssVars() for runtime values." },
        { selector: "AssignmentExpression[left.property.name='cssText']", message: "Don't write CSS text: use Tailwind classes." },
        { selector: "CallExpression[callee.property.name='setAttribute'][arguments.0.value='style']", message: "Don't set the style attribute: use Tailwind classes." },
        { selector: "CallExpression[callee.property.name='setProperty'][callee.object.property.name='style'][arguments.0.type='Literal']:not([arguments.0.value=/^--/])", message: "Only CSS variables (--name) may be set from code." },
      ],
    },
  },
  // Override default ignores of eslint-config-next.
  globalIgnores([
    // Default ignores of eslint-config-next:
    ".next/**",
    ".next-sandbox/**",
    "out/**",
    "build/**",
    "next-env.d.ts",
  ]),
]);

export default eslintConfig;
