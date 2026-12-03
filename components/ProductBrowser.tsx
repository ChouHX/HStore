"use client";

import { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import type { StoreProduct, User } from "@/lib/types";
import type { Announcement, StoreBoard, StoreInitialProducts, StoreSubCategory } from "@/lib/api-types";
import { formatPrice } from "@/lib/format";
import {
  IconApps,
  IconChevronLeft,
  IconChevronRight,
  IconClose,
  IconLayout,
  IconSearch,
  IconSort,
  IconUnorderedList,
} from "./store/icons";
import { HeroSection } from "./store/HeroSection";
import { StoreHeader } from "./store/StoreHeader";
import { isPopupMutedToday } from "./store/popupMute";
import { isSoldOut } from "./store/selfStock";
import {
  boardImg,
  catImg,
  cleanBoardName,
  matchBoardByKeywords,
  productImg,
  productTitle,
} from "./store/productView";

const PurchaseModal = lazy(() =>
  import("./PurchaseModal").then((m) => ({ default: m.PurchaseModal })),
);
const PopupAnnouncement = lazy(() =>
  import("./store/PopupAnnouncement").then((m) => ({ default: m.PopupAnnouncement })),
);

interface Props {
  boards: StoreBoard[];
  configured: boolean;
  lastSync: number | null;
  user: User | null;
  discount: number;
  announcements: Announcement[];
  popup: Announcement | null;
  /** 首页 HTML 内联的首屏商品快照，命中时免去首次 /api/store/products 往返 */
  initialProducts?: StoreInitialProducts | null;
}

type SortKey = "name-asc" | "price-asc" | "price-desc" | "stock-desc";
const PAGE_SIZE = 20;

const SORTS: { value: SortKey; label: string }[] = [
  { value: "name-asc", label: "名称排序" },
  { value: "price-asc", label: "价格从低到高" },
  { value: "price-desc", label: "价格从高到低" },
  { value: "stock-desc", label: "库存优先" },
];

const tagBase = "inline-flex h-5 items-center rounded-[2px] px-1.5 text-[12px] leading-none whitespace-nowrap";

function stockTag(p: StoreProduct) {
  // 自营与上游统一展示真实库存条数；库存为 0 即缺货
  if (p.stockCount < 0) return <span className={`${tagBase} bg-[#f2f3f5] text-[#4e5969]`}>库存 -</span>;
  if (p.stockCount === 0) {
    if (isSoldOut(p)) return <span className={`${tagBase} bg-[#ffece8] text-[#f53f3f]`}>缺货</span>;
    return <span className={`${tagBase} bg-[#fff7e8] text-[#ff7d00]`}>库存 0</span>;
  }
  return <span className={`${tagBase} bg-[#e8ffea] text-[#00b42a]`}>库存 {p.stockCount}</span>;
}

function CategoryChips({
  items,
  dirFilter,
  onPick,
}: {
  items: StoreSubCategory[];
  dirFilter: number;
  onPick: (id: number) => void;
}) {
  const cls = (active: boolean) =>
    `flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-3 py-1 text-[12px] transition cursor-pointer ${
      active
        ? "border-[#165dff] bg-[#e8f3ff] text-[#165dff]"
        : "border-[#e5e6eb] bg-white text-[#4e5969] hover:border-[#c9cdd4]"
    }`;
  return (
    <div className="no-scrollbar -mx-4 flex gap-2 overflow-x-auto px-4 pb-1 sm:mx-0 sm:flex-wrap sm:overflow-visible sm:px-0 sm:pb-0">
      <button type="button" onClick={() => onPick(0)} className={cls(dirFilter === 0)}>
        全部商品
      </button>
      {items.map((c) => (
        <button key={c.id} type="button" onClick={() => onPick(c.id)} className={cls(dirFilter === c.id)}>
          {catImg(c.img) && (
            <img
              src={catImg(c.img)!}
              alt=""
              width={16}
              height={16}
              className="h-4 w-4 shrink-0 rounded-full object-cover"
              loading="lazy"
              decoding="async"
            />
          )}
          {c.name}
        </button>
      ))}
    </div>
  );
}

/** 商品加载骨架：按当前布局渲染占位卡片，整体呼吸动画 */
function ProductSkeleton({ mode, count = 8 }: { mode: "list" | "grid"; count?: number }) {
  const items = Array.from({ length: count }, (_, i) => i);
  const bar = "rounded bg-[#eef0f3]";

  if (mode === "list") {
    return (
      <div className="flex flex-col gap-2">
        {items.map((i) => (
          <div key={i} className="flex animate-pulse items-center gap-3 rounded border border-[#e5e6eb] bg-white p-3">
            <div className="h-12 w-12 shrink-0 rounded-full bg-[#eef0f3]" />
            <div className="min-w-0 flex-1 space-y-2">
              <div className={`h-3 w-3/5 ${bar}`} />
              <div className={`h-3 w-2/5 ${bar}`} />
              <div className="flex gap-1.5 pt-0.5">
                <div className={`h-4 w-10 ${bar}`} />
                <div className={`h-4 w-14 ${bar}`} />
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-3">
              <div className={`h-5 w-14 ${bar}`} />
              <div className={`h-6 w-14 ${bar}`} />
            </div>
          </div>
        ))}
      </div>
    );
  }

  return (
    <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
      {items.map((i) => (
        <div key={i} className="flex animate-pulse flex-col gap-2 rounded border border-[#e5e6eb] bg-white p-3">
          <div className="flex gap-2">
            <div className="h-12 w-12 shrink-0 rounded-full bg-[#eef0f3]" />
            <div className="min-w-0 flex-1 space-y-2 pt-0.5">
              <div className={`h-3 w-full ${bar}`} />
              <div className={`h-3 w-2/3 ${bar}`} />
            </div>
          </div>
          <div className="mt-1 flex gap-1.5">
            <div className={`h-4 w-10 ${bar}`} />
            <div className={`h-4 w-14 ${bar}`} />
          </div>
          <div className="mt-auto flex items-end justify-between pt-1">
            <div className={`h-5 w-16 ${bar}`} />
            <div className={`h-6 w-14 ${bar}`} />
          </div>
        </div>
      ))}
    </div>
  );
}

function ProductCard({
  p,
  discount,
  onBuy,
  mode = "grid",
  eager = false,
}: {
  p: StoreProduct;
  discount: number;
  onBuy: (p: StoreProduct) => void;
  mode?: "grid" | "list";
  eager?: boolean;
}) {
  const outOfStock = isSoldOut(p);
  const disabled = p.status !== 1 || outOfStock;
  const price = Number((p.finalPrice * discount).toFixed(4));
  const imgSrc = productImg(p);

  const buyBtn = (
    <button
      type="button"
      disabled={disabled}
      onClick={() => onBuy(p)}
      className={`inline-flex h-7 items-center justify-center rounded-[2px] px-3 text-[12px] font-medium transition ${
        disabled
          ? "cursor-not-allowed bg-[#94bfff] text-white"
          : "cursor-pointer bg-[#165dff] text-white hover:bg-[#4080ff]"
      }`}
    >
      {outOfStock ? "缺货" : "购买"}
    </button>
  );

  if (mode === "list") {
    return (
      <div className="flex items-center gap-3 rounded border border-[#e5e6eb] bg-white p-3 transition hover:shadow-md">
        <div className="h-12 w-12 shrink-0 overflow-hidden rounded bg-[#f7f8fa]">
          {imgSrc && (
            <img
              src={imgSrc}
              alt=""
              width={48}
              height={48}
              loading={eager ? "eager" : "lazy"}
              decoding="async"
              className="h-full w-full object-cover"
              onError={(e) => {
                e.currentTarget.style.display = "none";
              }}
            />
          )}
        </div>
        <div className="min-w-0 flex-1">
          <div className="clamp-2 text-[13px] leading-snug" title={productTitle(p)}>
            {productTitle(p)}
          </div>
          {p.customDesc && <div className="clamp-2 mt-1 text-[11px] text-[#86909c]">{p.customDesc}</div>}
          <div className="mt-1 flex flex-wrap gap-1">
            {p.goodsType === 3 ? (
              <span className={`${tagBase} bg-[#f2f3f5] text-[#4e5969]`}>直充</span>
            ) : (
              <span className="hidden sm:inline-flex">
                <span className={`${tagBase} bg-[#f2f3f5] text-[#4e5969]`}>卡券</span>
              </span>
            )}
            {stockTag(p)}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-3">
          <div className="text-[18px] font-semibold text-[#f53f3f]">
            <span className="text-[12px]">¥</span>
            {formatPrice(price)}
          </div>
          {buyBtn}
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-2 rounded border border-[#e5e6eb] bg-white p-3 transition hover:shadow-md">
      <div className="flex gap-2">
        <div className="h-12 w-12 shrink-0 overflow-hidden rounded bg-[#f7f8fa]">
          {imgSrc && (
            <img
              src={imgSrc}
              alt=""
              width={48}
              height={48}
              loading={eager ? "eager" : "lazy"}
              decoding="async"
              className="h-full w-full object-cover"
              onError={(e) => {
                e.currentTarget.style.display = "none";
              }}
            />
          )}
        </div>
        <div className="min-w-0 flex-1">
          <div className="clamp-2 text-[13px] leading-snug" title={productTitle(p)}>
            {productTitle(p)}
          </div>
          <div className="mt-1 flex flex-wrap gap-1">
            {p.goodsType === 3 ? (
              <span className={`${tagBase} bg-[#f2f3f5] text-[#4e5969]`}>直充</span>
            ) : (
              <span className="hidden sm:inline-flex">
                <span className={`${tagBase} bg-[#f2f3f5] text-[#4e5969]`}>卡券</span>
              </span>
            )}
            {stockTag(p)}
          </div>
        </div>
      </div>
      {p.customDesc && <div className="clamp-2 text-[11px] text-[#86909c]">{p.customDesc}</div>}
      <div className="mt-auto flex items-end justify-between pt-1">
        <div className="text-[18px] font-semibold text-[#f53f3f]">
          <span className="text-[12px]">¥</span>
          {formatPrice(price)}
        </div>
        {buyBtn}
      </div>
    </div>
  );
}

function StorePagination({
  total,
  current,
  totalPages,
  onChange,
}: {
  total: number;
  current: number;
  totalPages: number;
  onChange: (p: number) => void;
}) {
  const pages: (number | "...")[] = [];
  if (totalPages <= 7) {
    for (let i = 1; i <= totalPages; i++) pages.push(i);
  } else {
    pages.push(1);
    if (current > 3) pages.push("...");
    const start = Math.max(2, current - 1);
    const end = Math.min(totalPages - 1, current + 1);
    for (let i = start; i <= end; i++) pages.push(i);
    if (current < totalPages - 2) pages.push("...");
    pages.push(totalPages);
  }

  return (
    <div className="flex flex-wrap items-center justify-center gap-1.5 text-[13px]">
      <span className="mr-1 text-[12px] text-[#4e5969]">共 {total} 条</span>
      <button
        type="button"
        disabled={current <= 1}
        aria-label="上一页"
        onClick={() => onChange(current - 1)}
        className="inline-flex h-8 w-8 items-center justify-center rounded-[2px] border border-[#e5e6eb] bg-white text-[#4e5969] transition hover:border-[#165dff] hover:text-[#165dff] disabled:cursor-not-allowed disabled:opacity-40 cursor-pointer"
      >
        <IconChevronLeft />
      </button>
      {pages.map((p, idx) =>
        p === "..." ? (
          <span key={`e-${idx}`} className="px-1 text-[#86909c]">
            …
          </span>
        ) : (
          <button
            key={p}
            type="button"
            onClick={() => onChange(p)}
            className={`inline-flex h-8 min-w-8 items-center justify-center rounded-[2px] border px-2 text-[13px] transition cursor-pointer ${
              p === current
                ? "border-[#165dff] bg-[#e8f3ff] font-medium text-[#165dff]"
                : "border-[#e5e6eb] bg-white text-[#4e5969] hover:border-[#165dff] hover:text-[#165dff]"
            }`}
          >
            {p}
          </button>
        ),
      )}
      <button
        type="button"
        disabled={current >= totalPages}
        aria-label="下一页"
        onClick={() => onChange(current + 1)}
        className="inline-flex h-8 w-8 items-center justify-center rounded-[2px] border border-[#e5e6eb] bg-white text-[#4e5969] transition hover:border-[#165dff] hover:text-[#165dff] disabled:cursor-not-allowed disabled:opacity-40 cursor-pointer"
      >
        <IconChevronRight />
      </button>
    </div>
  );
}

export function ProductBrowser({
  boards,
  configured,
  lastSync,
  user,
  discount,
  announcements,
  popup,
  initialProducts,
}: Props) {
  const [searchParams, setSearchParams] = useSearchParams();
  const initialQuery = searchParams.get("q")?.trim() ?? "";
  const initialBoardId = boards[0]?.id ?? null;

  const hasMatchingInitial = Boolean(
    initialProducts &&
      initialProducts.page === 1 &&
      initialProducts.sort === "name-asc" &&
      (initialQuery
        ? initialProducts.keyword === initialQuery
        : !initialProducts.keyword && initialProducts.boardId === initialBoardId),
  );

  const [purchaseProduct, setPurchaseProduct] = useState<StoreProduct | null>(null);
  const [boardId, setBoardId] = useState<number | null>(initialBoardId);
  const [dirFilter, setDirFilter] = useState(0);
  const [query, setQuery] = useState(initialQuery);
  const [sort, setSort] = useState<SortKey>("name-asc");
  const [layout, setLayout] = useState<"list" | "2" | "4">("4");
  const [page, setPage] = useState(1);
  const [items, setItems] = useState<StoreProduct[]>(() => (hasMatchingInitial ? initialProducts!.items : []));
  const [total, setTotal] = useState<number>(() => (hasMatchingInitial ? initialProducts!.total : 0));
  const [loading, setLoading] = useState(false);
  const [isDesktop, setIsDesktop] = useState(true);
  const [mobileSortOpen, setMobileSortOpen] = useState(false);
  const mobileSortRef = useRef<HTMLDivElement>(null);
  // 首屏命中 HTML 内联商品快照时跳过首次 useEffect 重复拉取
  const skipFirstLoadRef = useRef(hasMatchingInitial);
  // 公告弹窗受控：关闭后 header 右侧常驻公告 icon，可随时重新打开
  const [noticeOpen, setNoticeOpen] = useState(false);

  useEffect(() => {
    const mq = window.matchMedia("(min-width: 1024px)");
    const sync = () => setIsDesktop(mq.matches);
    sync();
    mq.addEventListener("change", sync);
    return () => mq.removeEventListener("change", sync);
  }, []);

  useEffect(() => {
    if (!mobileSortOpen) return;
    function onPointerDown(e: MouseEvent) {
      if (mobileSortRef.current && !mobileSortRef.current.contains(e.target as Node)) {
        setMobileSortOpen(false);
      }
    }
    document.addEventListener("mousedown", onPointerDown);
    return () => document.removeEventListener("mousedown", onPointerDown);
  }, [mobileSortOpen]);

  // 进入首页自动弹出公告；当天点过「今天不再提示」则保持收起
  useEffect(() => {
    if (!popup) {
      setNoticeOpen(false);
      return;
    }
    setNoticeOpen(!isPopupMutedToday(popup.id));
  }, [popup]);

  function closeNotice() {
    setNoticeOpen(false);
  }

  const activeBoard = boards.find((b) => b.id === boardId) ?? null;
  const searching = query.trim().length > 0;
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE));

  const load = useCallback(async () => {
    const searching = query.trim().length > 0;
    if (!searching && !boardId) {
      setItems([]);
      setTotal(0);
      return;
    }
    setLoading(true);
    try {
      const sp = new URLSearchParams({
        page: String(page),
        pageSize: String(PAGE_SIZE),
        sort,
      });
      if (searching) {
        sp.set("keyword", query.trim());
      } else {
        sp.set("rootId", String(boardId));
        if (dirFilter) sp.set("dirId", String(dirFilter));
      }
      const j = await fetch(`/api/store/products?${sp}`).then((r) => r.json());
      if (j.ok) {
        const list = j.items as StoreProduct[];
        setItems(list);
        setTotal(j.total as number);
        if (page > 1 && list.length === 0) setPage(1);
      }
    } finally {
      setLoading(false);
    }
  }, [boardId, dirFilter, query, sort, page]);

  useEffect(() => {
    if (skipFirstLoadRef.current) {
      skipFirstLoadRef.current = false;
      return;
    }
    load();
  }, [load]);

  // 当板块列表异步变化且当前 boardId 不在列表中时自动修正，避免空白
  useEffect(() => {
    if (boards.length === 0) {
      if (boardId !== null) setBoardId(null);
      return;
    }
    if (!boards.some((b) => b.id === boardId)) {
      setBoardId(boards[0].id);
    }
  }, [boards, boardId]);

  const qParam = searchParams.get("q");
  useEffect(() => {
    if (qParam !== null) {
      setQuery(qParam.trim());
      setPage(1);
    }
  }, [qParam]);

  // 支持 /?goods=<id> 直达商品：从兑换中心等外部页面点商品卡片进来时，
  // 列表可能还没加载到该商品，这里用详情接口取到后直接打开购买弹窗。
  const goodsParam = searchParams.get("goods");
  const openedGoodsRef = useRef<number | null>(null);

  useEffect(() => {
    const id = Number(goodsParam);
    if (!Number.isFinite(id) || id <= 0) return;
    if (openedGoodsRef.current === id) return;

    let cancelled = false;
    void (async () => {
      try {
        const j = await fetch(`/api/goods/detail?id=${id}`).then((r) => r.json());
        if (cancelled || !j.ok) return;
        const d = j.detail as Record<string, unknown> | undefined;
        if (!d) return;
        openedGoodsRef.current = id;
        // 详情接口的 finalPrice / salesPrice 已统一为本站销售价，绝非上游成本价。
        setPurchaseProduct({
          goodsId: Number(d.goodsId ?? id),
          name: String(d.name ?? ""),
          finalPrice: Number(d.finalPrice ?? d.salesPrice ?? 0),
          stockCount: Number(d.stockCount ?? 0),
          status: Number(d.status ?? 1),
          imgUrl: String(d.imgUrl ?? ""),
          customImg: (d.customImg as string | null | undefined) ?? undefined,
          customName: (d.customName as string | null | undefined) ?? undefined,
          customDesc: (d.customDesc as string | null | undefined) ?? undefined,
          fulfillment: d.fulfillment === "self" ? "self" : undefined,
        } as StoreProduct);
      } catch {
        // 打开失败不影响正常浏览
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [goodsParam]);

  function applySearch(v: string) {
    setQuery(v);
    setPage(1);
    if (!v.trim() && searchParams.get("q")) {
      const next = new URLSearchParams(searchParams);
      next.delete("q");
      setSearchParams(next, { replace: true });
    }
  }

  // 关闭弹窗时把 goods 参数清掉，避免刷新后又被自动打开。
  function closePurchase() {
    setPurchaseProduct(null);
    if (searchParams.get("goods")) {
      const next = new URLSearchParams(searchParams);
      next.delete("goods");
      setSearchParams(next, { replace: true });
    }
    openedGoodsRef.current = null;
  }

  function pickBoard(id: number) {
    setBoardId(id);
    setDirFilter(0);
    setPage(1);
  }
  function pickDir(id: number) {
    setDirFilter(id);
    setPage(1);
  }
  function handleBuy(p: StoreProduct) {
    // 购买按钮始终打开购买弹窗：历史订单只从「订单查询 / 我的订单」进入，
    // 避免买过一次后再次购买被自动跳转到旧订单详情。
    setPurchaseProduct(p);
  }

  const layoutBtnCls = (active: boolean) =>
    `inline-flex h-7 w-7 items-center justify-center rounded-[2px] transition cursor-pointer ${
      active
        ? "bg-[#165dff] text-white"
        : "text-[#4e5969] hover:bg-[#f2f3f5] hover:text-[#1d2129]"
    }`;

  return (
    <div className="min-h-screen">
      <StoreHeader
        user={user}
        searchQuery={query}
        onSearch={applySearch}
        announcements={announcements}
        hasPopup={!!popup}
        onOpenNotice={() => setNoticeOpen(true)}
      />

      <main className="mx-auto max-w-[1200px] px-4 py-4">
        {!configured && (
          <div className="mb-3 rounded border border-[#ffcf8b] bg-[#fff7e8] px-3 py-2 text-[12px] text-[#d25f00]">
            商品服务暂不可用，请联系客服处理。
          </div>
        )}

        <HeroSection
          announcements={announcements}
          hasPopup={!!popup}
          isLoggedIn={Boolean(user)}
          onOpenNotice={() => setNoticeOpen(true)}
          onSelectBoardKeywords={(words) => {
            if (query) applySearch("");
            const target = matchBoardByKeywords(boards, words);
            if (target) pickBoard(target.id);
          }}
        />

        {boards.length === 0 ? (
          <div className="flex h-40 items-center justify-center text-[13px] text-[#86909c]">
            暂无上架商品，请管理员在「商品同步」中导入。
          </div>
        ) : (
          <>
            {/* 板块卡片 */}
            {!searching && (
              <div
                id="store-products"
                className="no-scrollbar -mx-4 mb-1 flex gap-2 overflow-x-auto px-4 pb-1 sm:mx-0 sm:flex-wrap sm:overflow-visible sm:px-0 sm:pb-0"
              >
                {boards.map((b) => {
                  const active = b.id === boardId;
                  return (
                    <button
                      key={b.id}
                      type="button"
                      onClick={() => pickBoard(b.id)}
                      title={b.name}
                      className={`flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full border px-3 py-1.5 text-[12px] transition cursor-pointer ${
                        active
                          ? "border-[#165dff] bg-[#e8f3ff] font-medium text-[#165dff]"
                          : "border-[#e5e6eb] bg-white text-[#1d2129] hover:border-[#c9cdd4]"
                      }`}
                    >
                      {boardImg(b.id, b.img) && (
                        <img
                          src={boardImg(b.id, b.img)!}
                          alt=""
                          width={20}
                          height={20}
                          className="h-5 w-5 shrink-0 rounded-full object-cover"
                          loading="lazy"
                          decoding="async"
                        />
                      )}
                      <span>{cleanBoardName(b.name)}</span>
                      <span className={`text-[11px] ${active ? "text-[#165dff]/70" : "text-[#86909c]"}`}>
                        {b.total}
                      </span>
                    </button>
                  );
                })}
              </div>
            )}

            {!searching && activeBoard && (
              <div className="mt-3">
                <CategoryChips items={activeBoard.children} dirFilter={dirFilter} onPick={pickDir} />
              </div>
            )}

            {(activeBoard || searching) && (
              <div className="mt-3">
                <div className="min-w-0">
                  {searching && (
                    <div className="mb-3 flex items-center justify-between gap-2">
                      <div className="text-[13px]">
                        搜索 “<span className="font-medium">{query}</span>” 的结果
                        <span className="ml-2 text-[12px] text-[#86909c]">共 {total} 件</span>
                      </div>
                      <button
                        type="button"
                        onClick={() => applySearch("")}
                        className="inline-flex h-7 items-center rounded-[2px] bg-[#f2f3f5] px-3 text-[12px] text-[#4e5969] transition hover:bg-[#e5e6eb] cursor-pointer"
                      >
                        清除搜索
                      </button>
                    </div>
                  )}

                  <div className="mb-3 flex items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-1 items-center gap-2">
                      <span className="hidden md:inline-block">
                        <select
                          aria-label="排序方式"
                          value={sort}
                          onChange={(e) => {
                            setSort(e.target.value as SortKey);
                            setPage(1);
                          }}
                          className="h-8 w-[140px] rounded-[2px] border border-[#e5e6eb] bg-white px-2.5 text-[13px] text-[#1d2129] outline-none transition hover:border-[#c9cdd4] focus:border-[#165dff]"
                        >
                          {SORTS.map((s) => (
                            <option key={s.value} value={s.value}>
                              {s.label}
                            </option>
                          ))}
                        </select>
                      </span>

                      <div className="relative md:hidden" ref={mobileSortRef}>
                        <button
                          type="button"
                          aria-label="排序"
                          onClick={() => setMobileSortOpen((v) => !v)}
                          className="inline-flex h-8 items-center gap-1.5 rounded-[2px] border border-[#e5e6eb] bg-white px-3 text-[13px] text-[#4e5969] cursor-pointer"
                        >
                          <IconSort />
                          排序
                        </button>
                        {mobileSortOpen && (
                          <div className="absolute left-0 top-full z-20 mt-1 min-w-[140px] rounded border border-[#e5e6eb] bg-white py-1 shadow-lg">
                            {SORTS.map((s) => (
                              <button
                                key={s.value}
                                type="button"
                                onClick={() => {
                                  setSort(s.value);
                                  setPage(1);
                                  setMobileSortOpen(false);
                                }}
                                className={`flex w-full items-center px-3 py-2 text-left text-[13px] transition hover:bg-[#f2f3f5] cursor-pointer ${
                                  sort === s.value ? "font-medium text-[#165dff]" : "text-[#1d2129]"
                                }`}
                              >
                                {s.label}
                              </button>
                            ))}
                          </div>
                        )}
                      </div>

                      {/* 桌面端搜索框：紧跟在排序控件右侧 */}
                      <span className="hidden min-w-0 flex-1 md:block">
                        <div className="flex h-8 max-w-[360px] items-center overflow-hidden rounded-[2px] border border-[#e5e6eb] bg-white transition focus-within:border-[#165dff]">
                          <input
                            type="text"
                            value={query}
                            placeholder="搜索全部商品名称 / 编号"
                            onChange={(e) => applySearch(e.target.value)}
                            className="h-full min-w-0 flex-1 bg-transparent px-3 text-[13px] text-[#1d2129] outline-none placeholder:text-[#86909c]"
                          />
                          {query && (
                            <button
                              type="button"
                              aria-label="清除搜索"
                              onClick={() => applySearch("")}
                              className="inline-flex h-8 w-7 items-center justify-center text-[#86909c] hover:text-[#1d2129] cursor-pointer"
                            >
                              <IconClose className="h-3 w-3" />
                            </button>
                          )}
                          <span className="inline-flex h-8 w-8 items-center justify-center text-[#86909c]">
                            <IconSearch />
                          </span>
                        </div>
                      </span>
                    </div>

                    <div className="flex shrink-0 items-center gap-2">
                      <span className="hidden text-[12px] text-[#86909c] lg:inline">
                        共 {total} 件
                        {lastSync && <span className="ml-3">更新于 {new Date(lastSync).toLocaleString("zh-CN")}</span>}
                      </span>
                      <div className="flex items-center gap-0.5">
                        <button
                          type="button"
                          title="列表"
                          aria-label="列表"
                          className={layoutBtnCls(layout === "list")}
                          onClick={() => setLayout("list")}
                        >
                          <IconUnorderedList />
                        </button>
                        <button
                          type="button"
                          title="两列"
                          aria-label="两列"
                          className={layoutBtnCls(layout === "2" || (!isDesktop && layout === "4"))}
                          onClick={() => setLayout("2")}
                        >
                          <IconApps />
                        </button>
                        <span className="hidden lg:inline-flex">
                          <button
                            type="button"
                            title="四列"
                            aria-label="四列"
                            className={layoutBtnCls(layout === "4")}
                            onClick={() => setLayout("4")}
                          >
                            <IconLayout />
                          </button>
                        </span>
                      </div>
                    </div>
                  </div>

                  {loading ? (
                    <ProductSkeleton mode={layout === "list" ? "list" : "grid"} />
                  ) : items.length === 0 ? (
                    <div className="flex h-40 items-center justify-center text-[13px] text-[#86909c]">
                      该分类暂无商品
                    </div>
                  ) : (
                    <div
                      className={
                        layout === "list"
                          ? "grid grid-cols-1 gap-2"
                          : layout === "2"
                            ? "grid grid-cols-2 gap-3"
                            : "grid grid-cols-2 gap-3 lg:grid-cols-4"
                      }
                    >
                      {items.map((p, idx) => (
                        <ProductCard
                          key={p.goodsId}
                          p={p}
                          discount={discount}
                          onBuy={handleBuy}
                          mode={layout === "list" ? "list" : "grid"}
                          eager={idx < 8}
                        />
                      ))}
                    </div>
                  )}

                  {totalPages > 1 && (
                    <div className="mt-4 flex justify-center">
                      <StorePagination
                        total={total}
                        current={Math.min(page, totalPages)}
                        totalPages={totalPages}
                        onChange={setPage}
                      />
                    </div>
                  )}
                </div>
              </div>
            )}
          </>
        )}
      </main>

      {popup && noticeOpen && (
        <Suspense fallback={null}>
          <PopupAnnouncement
            popup={popup}
            open={noticeOpen}
            onOpenChange={(next) => (next ? setNoticeOpen(true) : closeNotice())}
          />
        </Suspense>
      )}

      {purchaseProduct && (
        <Suspense fallback={null}>
          <PurchaseModal
            product={purchaseProduct}
            open
            discount={discount}
            user={user}
            onOpenChange={(o) => {
              if (!o) closePurchase();
            }}
            onDone={() => load()}
          />
        </Suspense>
      )}
    </div>
  );
}
