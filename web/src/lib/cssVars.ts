type Vars = Record<`--${string}`, string | number>;

// For the few values only known at runtime (a bar's width, a tooltip's place).
// Returns a ref that sets CSS variables, which a Tailwind class then reads:
//   <div ref={cssVars({ "--w": "40%" })} className="w-(--w)" />
// Anything known ahead of time belongs in a class; ESLint rejects `style=`.
export const cssVars = (vars: Vars) => (el: HTMLElement | SVGElement | null) => {
  if (!el) return;
  for (const [name, value] of Object.entries(vars)) el.style.setProperty(name, String(value));
};
