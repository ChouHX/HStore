/** 全屏加载占位（零重依赖，首屏无须加载 Arco Spin） */
export function PageLoading({ tip = "加载中…" }: { tip?: string }) {
  return (
    <div className="flex min-h-[60vh] flex-col items-center justify-center gap-3">
      <svg
        className="h-6 w-6 animate-spin text-[#165dff]"
        viewBox="0 0 24 24"
        fill="none"
        aria-hidden="true"
      >
        <circle className="opacity-20" cx="12" cy="12" r="9.5" stroke="currentColor" strokeWidth="2.5" />
        <path
          d="M21.5 12a9.5 9.5 0 0 0-9.5-9.5"
          stroke="currentColor"
          strokeWidth="2.5"
          strokeLinecap="round"
        />
      </svg>
      <div className="text-[12px] text-[#86909c]">{tip}</div>
    </div>
  );
}
