import { useCallback, useEffect, useState } from "react";
import { ProductBrowser } from "@/components/ProductBrowser";
import type { StoreHome, StoreInitialData, StoreInitialProducts } from "@/lib/api-types";
import { PageLoading } from "@/src/components/PageLoading";
import { primeSession, useSession } from "@/src/hooks/useSession";

declare global {
  interface Window {
    __HSTORE_INIT__?: StoreInitialData;
  }
}

/** 一次性消费 Go 后端注入到 index.html 的首屏数据，避免首页白屏等待两次 API 往返 */
function consumeInitialStore(): StoreInitialData | null {
  if (typeof window === "undefined" || !window.__HSTORE_INIT__) return null;
  const init = window.__HSTORE_INIT__;
  delete window.__HSTORE_INIT__;
  if (init.home) {
    primeSession(init.home.user ?? null);
  }
  return init;
}

export function HomePage() {
  const [initial] = useState<StoreInitialData | null>(() => consumeInitialStore());
  const [data, setData] = useState<StoreHome | null>(() => initial?.home ?? null);
  const [initialProducts] = useState<StoreInitialProducts | null>(() => initial?.products ?? null);
  const [error, setError] = useState("");
  const sessionUser = useSession();

  const load = useCallback(async () => {
    setError("");
    try {
      const j = await fetch("/api/store/home").then((r) => r.json());
      if (j.ok) setData(j as StoreHome);
      else setError(j.message ?? "加载失败");
    } catch {
      setError("网络错误，请稍后重试");
    }
  }, []);

  useEffect(() => {
    if (data) return;
    load();
  }, [data, load]);

  if (error) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3">
        <div className="text-[14px] text-[#f53f3f]">{error}</div>
        <button
          type="button"
          onClick={load}
          className="inline-flex h-7 items-center rounded-[2px] bg-[#f2f3f5] px-3 text-[12px] text-[#4e5969] transition hover:bg-[#e5e6eb] cursor-pointer"
        >
          重试
        </button>
      </div>
    );
  }

  if (!data) return <PageLoading tip="正在加载商城…" />;

  return (
    <ProductBrowser
      boards={data.boards ?? []}
      configured={data.configured}
      lastSync={data.lastSync || null}
      user={sessionUser === undefined ? data.user : sessionUser}
      discount={data.discount ?? 1}
      announcements={data.announcements ?? []}
      popup={data.popup ?? null}
      initialProducts={initialProducts}
    />
  );
}
