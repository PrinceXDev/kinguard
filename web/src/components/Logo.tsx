export const Logo = ({ size = 22 }: { size?: number }) => {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden>
      <defs>
        <linearGradient id="kg-logo" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#c9c1ff" />
          <stop offset="1" stopColor="#8b7cff" />
        </linearGradient>
      </defs>
      <path d="M16 2 L28 7 V15 C28 22.5 22.8 28 16 30 C9.2 28 4 22.5 4 15 V7 Z" fill="url(#kg-logo)" />
      <path d="M11 16.5 L14.5 20 L21.5 12" stroke="#0b0b12" strokeWidth="2.6" fill="none" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
};
