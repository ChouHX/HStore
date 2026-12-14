"use client";

import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { formatPrice } from "@/lib/format";
import type { User } from "@/lib/types";
import type { Announcement } from "@/lib/api-types";
import { invalidateSession } from "@/src/hooks/useSession";
import {
  IconClose,
  IconEmail,
  IconFile,
  IconGift,
  IconHome,
  IconList,
  IconMenu,
  IconNotification,
  IconPoweroff,
  IconSearch,
  IconSettings,
  IconTool,
  IconUser,
} from "./icons";

const RichTextView = lazy(() =>
  import("@/components/common/RichTextView").then((m) => ({ default: m.RichTextView })),
);

interface Props {
  user: User | null;
  /** 当前页面标识：隐藏指向自身的入口按钮，改显示「返回商城」 */
  active?: "store" | "pickup" | "redeem" | "orders" | "toolbox";
  searchQuery?: string;
  onSearch?: (q: string) => void;
  announcements?: Announcement[];
  /** 是否有关键弹窗公告：有则 header 的公告按钮直接重新弹出该公告 */
  hasPopup?: boolean;
  onOpenNotice?: () => void;
}

const navBtnCls =
  "inline-flex h-7 items-center gap-1.5 rounded-[2px] bg-[#f2f3f5] px-2.5 text-[12px] text-[#4e5969] transition hover:bg-[#e5e6eb] hover:text-[#1d2129] cursor-pointer";

const iconBtnCls =
  "inline-flex h-7 w-7 items-center justify-center rounded-[2px] bg-[#f2f3f5] text-[#4e5969] transition hover:bg-[#e5e6eb] hover:text-[#1d2129] cursor-pointer";

const menuItemCls =
  "flex w-full items-center gap-2 px-3 py-2 text-left text-[13px] text-[#1d2129] transition hover:bg-[#f2f3f5] cursor-pointer";

export function StoreHeader({
  user,
  active = "store",
  searchQuery = "",
  onSearch,
  announcements = [],
  hasPopup = false,
  onOpenNotice,
}: Props) {
  const navigate = useNavigate();
  const isAdmin = user?.role === "admin";
  const [noticeOpen, setNoticeOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  const [desktopMenuOpen, setDesktopMenuOpen] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [kw, setKw] = useState(searchQuery);
  const [fallbackNotices, setFallbackNotices] = useState<Announcement[]>([]);
  const [noticesLoaded, setNoticesLoaded] = useState(false);

  const desktopMenuRef = useRef<HTMLDivElement>(null);
  const mobileMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setKw(searchQuery);
  }, [searchQuery]);

  // 点击外部或按 Esc 收起下拉菜单 / 弹窗 / 抽屉
  useEffect(() => {
    if (!desktopMenuOpen && !mobileMenuOpen && !noticeOpen && !searchOpen) return;
    function onPointerDown(e: MouseEvent) {
      const target = e.target as Node;
      if (desktopMenuOpen && desktopMenuRef.current && !desktopMenuRef.current.contains(target)) {
        setDesktopMenuOpen(false);
      }
      if (mobileMenuOpen && mobileMenuRef.current && !mobileMenuRef.current.contains(target)) {
        setMobileMenuOpen(false);
      }
    }
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === "Escape") {
        setDesktopMenuOpen(false);
        setMobileMenuOpen(false);
        setNoticeOpen(false);
        setSearchOpen(false);
      }
    }
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [desktopMenuOpen, mobileMenuOpen, noticeOpen, searchOpen]);

  // 子页面（订单查询 / 兑换中心）未预加载公告时，首次点开抽屉自动拉取一次公开公告
  function openNotice() {
    if (hasPopup && onOpenNotice) {
      onOpenNotice();
      return;
    }
    setNoticeOpen(true);
    if (announcements.length === 0 && !noticesLoaded) {
      setNoticesLoaded(true);
      fetch("/api/store/home")
        .then((r) => r.json())
        .then((j) => {
          if (j.ok && Array.isArray(j.announcements)) {
            setFallbackNotices(j.announcements as Announcement[]);
          }
        })
        .catch(() => {});
    }
  }

  const effectiveAnnouncements = announcements.length > 0 ? announcements : fallbackNotices;
  const noticeCount = effectiveAnnouncements.length;
  const noticeLabel = noticeCount > 0 ? `公告（${noticeCount}）` : "公告";

  async function logout() {
    await fetch("/api/auth/logout", { method: "POST" });
    invalidateSession();
    navigate("/");
  }

  // 公告入口只保留 header 顶部的公告按钮，菜单里不再重复放一项
  function onMenu(key: string) {
    setDesktopMenuOpen(false);
    setMobileMenuOpen(false);
    if (key === "search") setSearchOpen(true);
    else if (key === "home") navigate("/");
    else if (key === "pickup") navigate("/pickup");
    else if (key === "redeem") navigate("/redeem");
    else if (key === "toolbox") navigate("/toolbox");
    else if (key === "login") navigate("/login");
    else if (key === "account") navigate("/account/overview");
    else if (key === "orders") navigate("/account/orders");
    else if (key === "orderQuery") navigate("/orders");
    else if (key === "admin") navigate("/admin/overview");
    else if (key === "logout") logout();
  }

  function submitSearch(value: string) {
    if (onSearch) {
      onSearch(value);
    } else {
      const trimmed = value.trim();
      navigate(trimmed ? `/?q=${encodeURIComponent(trimmed)}` : "/");
    }
    setSearchOpen(false);
  }

  return (
    <header className="sticky top-0 z-20 border-b border-[#e5e6eb] bg-white">
      <div className="mx-auto flex h-14 max-w-[1200px] items-center justify-between gap-3 px-4">
        <div className="flex min-w-0 items-center gap-2">
          <Link to="/" className="flex shrink-0 items-center gap-2 text-[16px] font-semibold text-[#1d2129]">
            <img src="/favicon.svg" alt="HShop" width={28} height={28} className="h-7 w-7 rounded-md" />
            HShop
          </Link>
        </div>

        {/* 桌面端搜索框已下移到商品列表「名称排序」右侧（见 ProductBrowser），
            这里只保留移动端的搜索按钮 + 弹窗。 */}

        <div className="hidden items-center gap-3 md:flex">
          <span className="lg:hidden">
            <button
              type="button"
              className={iconBtnCls}
              aria-label={noticeLabel}
              title={noticeLabel}
              data-notice-anchor
              onClick={openNotice}
            >
              <IconNotification />
            </button>
          </span>
          {/* 微软取件 / 兑换中心 / 订单查询都是公开页面，未登录也保留入口。
              当前所在页面不再重复显示自己的入口，改为显示「返回商城」。 */}
          {active !== "store" && (
            <Link to="/" className={navBtnCls} aria-label="返回商城">
              <IconHome />
              <span className="hidden sm:inline">返回商城</span>
            </Link>
          )}
          {active !== "pickup" && (
            <Link to="/pickup" className={navBtnCls} aria-label="微软取件">
              <IconEmail />
              <span className="hidden sm:inline">微软取件</span>
            </Link>
          )}
          {active !== "redeem" && (
            <Link to="/redeem" className={navBtnCls} aria-label="兑换中心">
              <IconGift />
              <span className="hidden sm:inline">兑换中心</span>
            </Link>
          )}
          {active !== "orders" && (
            <Link to="/orders" className={navBtnCls} aria-label="订单查询">
              <IconFile />
              <span className="hidden sm:inline">订单查询</span>
            </Link>
          )}
          {active !== "toolbox" && (
            <Link to="/toolbox" className={navBtnCls} aria-label="工具箱">
              <IconTool />
              <span className="hidden sm:inline">工具箱</span>
            </Link>
          )}
          {user ? (
            <>
              <span className="hidden text-[13px] text-[#4e5969] sm:inline">
                余额 <span className="font-semibold text-[#f53f3f]">¥{formatPrice(user.balance)}</span>
              </span>
              <div className="relative" ref={desktopMenuRef}>
                <button
                  type="button"
                  onClick={() => setDesktopMenuOpen((v) => !v)}
                  className="inline-flex h-7 items-center gap-1.5 rounded-[2px] bg-[#f2f3f5] px-2 text-[#1d2129] transition hover:bg-[#e5e6eb] cursor-pointer"
                >
                  <span className="flex h-[22px] w-[22px] shrink-0 items-center justify-center rounded-full bg-[#165dff] text-[11px] font-medium text-white">
                    {(user.nickname || user.username).slice(0, 1).toUpperCase()}
                  </span>
                  <span className="max-w-[90px] truncate text-[12px]">{user.nickname || user.username}</span>
                </button>
                {desktopMenuOpen && (
                  <div className="absolute right-0 top-full z-30 mt-1.5 min-w-[170px] rounded border border-[#e5e6eb] bg-white py-1 shadow-lg">
                    <div className="mb-1 border-b border-[#e5e6eb] px-3 py-2 text-[12px] text-[#86909c] sm:hidden">
                      余额 <span className="font-semibold text-[#f53f3f]">¥{formatPrice(user.balance)}</span>
                    </div>
                    {active !== "store" && (
                      <button type="button" className={menuItemCls} onClick={() => onMenu("home")}>
                        <IconHome /> 返回商城
                      </button>
                    )}
                    <button type="button" className={menuItemCls} onClick={() => onMenu("account")}>
                      <IconUser /> 个人中心
                    </button>
                    <button type="button" className={menuItemCls} onClick={() => onMenu("orders")}>
                      <IconList /> 我的订单
                    </button>
                    {isAdmin && (
                      <button type="button" className={menuItemCls} onClick={() => onMenu("admin")}>
                        <IconSettings /> 管理后台
                      </button>
                    )}
                    <button type="button" className={menuItemCls} onClick={() => onMenu("logout")}>
                      <IconPoweroff /> 退出登录
                    </button>
                  </div>
                )}
              </div>
            </>
          ) : (
            /* 用 button 而不是 Link：依赖库（keycode-*.css）里有未分层的
               a{background-color:transparent}，按 Cascade Layers 规则会盖掉
               Tailwind utilities 层里的 bg-* 类，导致白字透明底看不见。 */
            <button
              type="button"
              onClick={() => navigate("/login")}
              className="inline-flex h-7 items-center rounded-[2px] bg-[#165dff] px-3 text-[12px] font-medium text-white transition hover:bg-[#4080ff] cursor-pointer"
            >
              登录 / 注册
            </button>
          )}
        </div>

        <div className="flex items-center gap-2 md:hidden">
          <button
            type="button"
            className={iconBtnCls}
            aria-label={noticeLabel}
            title={noticeLabel}
            data-notice-anchor
            onClick={openNotice}
          >
            <IconNotification />
          </button>
          <button
            type="button"
            className={iconBtnCls}
            aria-label="搜索"
            onClick={() => setSearchOpen(true)}
          >
            <IconSearch />
          </button>
          <div className="relative" ref={mobileMenuRef}>
            <button
              type="button"
              className={iconBtnCls}
              aria-label="菜单"
              onClick={() => setMobileMenuOpen((v) => !v)}
            >
              <IconMenu />
            </button>
            {mobileMenuOpen && (
              <div className="absolute right-0 top-full z-30 mt-1.5 min-w-[190px] rounded border border-[#e5e6eb] bg-white py-1 shadow-lg">
                {user && (
                  <div className="mb-1 flex items-center justify-between gap-2 border-b border-[#e5e6eb] px-3 py-2 text-[12px] text-[#86909c]">
                    <span className="truncate">{user.nickname || user.username}</span>
                    <span className="shrink-0 font-semibold text-[#f53f3f]">¥{formatPrice(user.balance)}</span>
                  </div>
                )}
                {/* 与桌面端一致：只显示「不在当前页面」的入口 */}
                {active !== "store" && (
                  <button type="button" className={menuItemCls} onClick={() => onMenu("home")}>
                    <IconHome /> 返回商城
                  </button>
                )}
                {active !== "pickup" && (
                  <button type="button" className={menuItemCls} onClick={() => onMenu("pickup")}>
                    <IconEmail /> 微软取件
                  </button>
                )}
                {active !== "redeem" && (
                  <button type="button" className={menuItemCls} onClick={() => onMenu("redeem")}>
                    <IconGift /> 兑换中心
                  </button>
                )}
                {active !== "orders" && (
                  <button type="button" className={menuItemCls} onClick={() => onMenu("orderQuery")}>
                    <IconFile /> 订单查询
                  </button>
                )}
                {active !== "toolbox" && (
                  <button type="button" className={menuItemCls} onClick={() => onMenu("toolbox")}>
                    <IconTool /> 工具箱
                  </button>
                )}
                {user ? (
                  <>
                    <button type="button" className={menuItemCls} onClick={() => onMenu("account")}>
                      <IconUser /> 个人中心
                    </button>
                    <button type="button" className={menuItemCls} onClick={() => onMenu("orders")}>
                      <IconList /> 我的订单
                    </button>
                    {isAdmin && (
                      <button type="button" className={menuItemCls} onClick={() => onMenu("admin")}>
                        <IconSettings /> 管理后台
                      </button>
                    )}
                    <button type="button" className={menuItemCls} onClick={() => onMenu("logout")}>
                      <IconPoweroff /> 退出登录
                    </button>
                  </>
                ) : (
                  <button type="button" className={menuItemCls} onClick={() => onMenu("login")}>
                    <IconUser /> 登录 / 注册
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      </div>

      {/* 公告侧边抽屉 */}
      {noticeOpen && (
        <div className="fixed inset-0 z-50 flex justify-end">
          <div className="fixed inset-0 bg-black/45" onClick={() => setNoticeOpen(false)} />
          <div className="relative z-10 flex h-full w-[320px] max-w-full flex-col bg-white shadow-xl">
            <div className="flex items-center justify-between border-b border-[#e5e6eb] px-4 py-3">
              <span className="text-[15px] font-medium text-[#1d2129]">公告</span>
              <button
                type="button"
                aria-label="关闭"
                onClick={() => setNoticeOpen(false)}
                className="inline-flex h-6 w-6 items-center justify-center rounded text-[#86909c] hover:bg-[#f2f3f5] hover:text-[#1d2129] cursor-pointer"
              >
                <IconClose />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto px-4 py-2">
              <div className="flex flex-col">
                {effectiveAnnouncements.length === 0 ? (
                  <div className="py-4 text-[12px] text-[#86909c]">暂无公告</div>
                ) : (
                  effectiveAnnouncements.map((a) => (
                    <div key={a.id} className="border-b border-[#f2f3f5] py-2.5 last:border-b-0">
                      <div className="flex items-baseline gap-2">
                        <span className="shrink-0 text-[11px] text-[#86909c]">
                          {new Date(a.createdAt).toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" })}
                        </span>
                        <span className="text-[12px] font-medium text-[#1d2129]">{a.title}</span>
                      </div>
                      {a.content && (
                        <Suspense fallback={null}>
                          <RichTextView
                            content={a.content}
                            className="mt-1 text-[12px] leading-relaxed text-[#4e5969]"
                          />
                        </Suspense>
                      )}
                    </div>
                  ))
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {/* 移动端搜索弹窗 */}
      {searchOpen && (
        <div className="fixed inset-0 z-50 flex items-start justify-center px-3 pt-24">
          <div className="fixed inset-0 bg-black/45" onClick={() => setSearchOpen(false)} />
          <div className="relative z-10 w-[420px] max-w-full rounded bg-white shadow-xl">
            <div className="flex items-center justify-between border-b border-[#e5e6eb] px-4 py-3">
              <span className="text-[15px] font-medium text-[#1d2129]">搜索商品</span>
              <button
                type="button"
                aria-label="关闭"
                onClick={() => setSearchOpen(false)}
                className="inline-flex h-6 w-6 items-center justify-center rounded text-[#86909c] hover:bg-[#f2f3f5] hover:text-[#1d2129] cursor-pointer"
              >
                <IconClose />
              </button>
            </div>
            <form
              className="p-4"
              onSubmit={(e) => {
                e.preventDefault();
                submitSearch(kw);
              }}
            >
              <div className="flex items-center overflow-hidden rounded-[2px] border border-[#e5e6eb] bg-[#f2f3f5] focus-within:border-[#165dff] focus-within:bg-white">
                <input
                  type="text"
                  autoFocus
                  value={kw}
                  placeholder="搜索全部商品名称 / 编号"
                  onChange={(e) => setKw(e.target.value)}
                  className="h-8 min-w-0 flex-1 bg-transparent px-3 text-[13px] text-[#1d2129] outline-none placeholder:text-[#86909c]"
                />
                {kw && (
                  <button
                    type="button"
                    aria-label="清除"
                    onClick={() => setKw("")}
                    className="inline-flex h-8 w-7 items-center justify-center text-[#86909c] hover:text-[#1d2129] cursor-pointer"
                  >
                    <IconClose className="h-3 w-3" />
                  </button>
                )}
                <button
                  type="submit"
                  aria-label="搜索"
                  className="inline-flex h-8 w-8 items-center justify-center text-[#4e5969] hover:text-[#165dff] cursor-pointer"
                >
                  <IconSearch />
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </header>
  );
}
