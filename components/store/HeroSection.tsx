"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { BANNERS, type Banner } from "@/lib/site";
import type { Announcement } from "@/lib/api-types";
import { contentToPlainText } from "@/lib/plain-text";
import { IconArrowRight, IconChevronLeft, IconChevronRight, IconNotification } from "./icons";

interface Props {
  announcements: Announcement[];
  /** 有关键弹窗公告时可从公告卡片右上角重新打开 */
  hasPopup?: boolean;
  isLoggedIn?: boolean;
  onOpenNotice?: () => void;
  /** 传关键词数组：命中任意一个词就切到该板块（板块名多为英文，单靠中文会匹配不到） */
  onSelectBoardKeywords?: (keywords: string[]) => void;
}

export function HeroSection({
  announcements,
  hasPopup = false,
  isLoggedIn = false,
  onOpenNotice,
  onSelectBoardKeywords,
}: Props) {
  const navigate = useNavigate();
  const [current, setCurrent] = useState(0);
  const [paused, setPaused] = useState(false);
  const touchStartX = useRef<number | null>(null);
  const total = BANNERS.length;

  const goTo = useCallback(
    (index: number) => {
      setCurrent(((index % total) + total) % total);
    },
    [total],
  );

  useEffect(() => {
    if (paused || total <= 1) return;
    const timer = setInterval(() => {
      setCurrent((prev) => (prev + 1) % total);
    }, 5400);
    return () => clearInterval(timer);
  }, [paused, total]);

  function handleAction(b: Banner) {
    if (b.action.type === "route") {
      navigate(b.action.href);
      return;
    }
    if (b.action.type === "recharge") {
      navigate(isLoggedIn ? "/account/overview?focus=recharge" : "/login");
      return;
    }
    if (b.action.type === "board") {
      const words = b.action.keywords?.length ? b.action.keywords : [b.action.keyword];
      onSelectBoardKeywords?.(words);
      document.getElementById("store-products")?.scrollIntoView({ behavior: "smooth", block: "start" });
    }
  }

  return (
    <section className="mb-4 grid gap-3 lg:grid-cols-3">
      <div
        className="store-hero group relative overflow-hidden rounded-xl shadow-[0_8px_24px_rgba(29,33,41,0.08)] ring-1 ring-black/5 lg:col-span-2"
        onMouseEnter={() => setPaused(true)}
        onMouseLeave={() => setPaused(false)}
        onTouchStart={(e) => {
          touchStartX.current = e.touches[0]?.clientX ?? null;
        }}
        onTouchEnd={(e) => {
          const start = touchStartX.current;
          touchStartX.current = null;
          if (start == null) return;
          const dx = (e.changedTouches[0]?.clientX ?? start) - start;
          if (Math.abs(dx) > 40) {
            goTo(dx < 0 ? current + 1 : current - 1);
          }
        }}
      >
        <div
          className="flex h-[188px] transition-transform duration-500 ease-out sm:h-[252px] lg:h-[268px]"
          style={{ transform: `translate3d(-${current * 100}%, 0, 0)` }}
        >
          {BANNERS.map((b, idx) => (
            <div
              key={b.title}
              className={`store-hero-slide relative h-full w-full shrink-0 overflow-hidden${idx === current ? " is-active" : ""}`}
              style={{ background: b.bg }}
            >
              {/* 细点阵纹理 + 柔光层次 */}
              <div
                className="pointer-events-none absolute inset-0 opacity-[0.12]"
                style={{
                  backgroundImage: "radial-gradient(rgba(255,255,255,0.9) 1px, transparent 1px)",
                  backgroundSize: "20px 20px",
                }}
              />
              <div className="pointer-events-none absolute -right-14 -top-20 h-60 w-60 rounded-full bg-white/15 blur-3xl" />
              <div className="pointer-events-none absolute -bottom-24 right-20 h-52 w-52 rounded-full bg-black/20 blur-3xl" />
              <div className="pointer-events-none absolute inset-x-0 bottom-0 h-20 bg-gradient-to-t from-black/25 to-transparent" />

              {/* 低资源矢量场景插画：移动端缩放呈现，桌面端完整展示 */}
              <div className="store-hero-art pointer-events-none absolute right-1 top-1/2 -translate-y-1/2 sm:right-5 lg:right-8">
                <img
                  src={b.image}
                  alt=""
                  width={280}
                  height={220}
                  decoding="async"
                  loading={idx === 0 ? "eager" : "lazy"}
                  fetchPriority={idx === 0 ? "high" : "auto"}
                  className="h-auto w-[124px] opacity-90 drop-shadow-[0_12px_24px_rgba(0,0,0,0.22)] sm:w-[216px] sm:opacity-100 lg:w-[244px]"
                />
              </div>

              <div className="store-hero-copy relative z-10 flex h-full max-w-[70%] flex-col justify-center px-5 pb-6 text-white sm:max-w-[62%] sm:px-8 sm:pb-7">
                <span className="w-fit rounded-full border border-white/30 bg-white/15 px-2.5 py-[3px] text-[11px] font-medium tracking-wide backdrop-blur-sm">
                  {b.badge}
                </span>
                <div className="mt-2 text-[18px] font-semibold leading-snug sm:text-[25px]">{b.title}</div>
                <div className="mt-1 line-clamp-2 text-[12px] leading-relaxed text-white/85 sm:text-[13px]">
                  {b.subtitle}
                </div>

                <div className="mt-2.5 hidden flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-white/85 sm:flex">
                  {b.highlights.map((h) => (
                    <span key={h} className="flex items-center gap-1">
                      <span className="h-1.5 w-1.5 rounded-full bg-white/85" />
                      {h}
                    </span>
                  ))}
                </div>

                <div className="mt-3 flex items-center">
                  <button
                    type="button"
                    className="store-hero-btn inline-flex h-7 items-center gap-1 rounded-full bg-white px-3.5 text-[12px] font-semibold text-[#1d2129] cursor-pointer"
                    onClick={() => handleAction(b)}
                  >
                    {b.ctaLabel}
                    <IconArrowRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            </div>
          ))}
        </div>

        {/* 底部条状指示器 */}
        <div className="absolute bottom-[18px] left-1/2 z-10 flex h-[5px] w-[84px] -translate-x-1/2 overflow-hidden rounded-full bg-white/30">
          {BANNERS.map((b, idx) => (
            <button
              key={b.title}
              type="button"
              aria-label={`切换到第 ${idx + 1} 张轮播`}
              onClick={() => goTo(idx)}
              className={`h-full flex-1 rounded-full transition-colors cursor-pointer ${
                idx === current ? "bg-white shadow-[0_0_8px_rgba(255,255,255,0.55)]" : "bg-transparent"
              }`}
            />
          ))}
        </div>

        {/* 右下角左右切换箭头（桌面端 hover 显示，与张数角标并排） */}
        <div className="hidden items-center gap-1.5 opacity-0 transition-opacity group-hover:opacity-100 md:flex">
          <button
            type="button"
            aria-label="上一张"
            onClick={() => goTo(current - 1)}
            className="absolute bottom-[11px] right-[94px] z-10 flex h-[26px] w-[26px] items-center justify-center rounded-full border border-white/35 bg-white/20 text-white backdrop-blur-sm transition hover:bg-white/40 cursor-pointer"
          >
            <IconChevronLeft className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            aria-label="下一张"
            onClick={() => goTo(current + 1)}
            className="absolute bottom-[11px] right-[62px] z-10 flex h-[26px] w-[26px] items-center justify-center rounded-full border border-white/35 bg-white/20 text-white backdrop-blur-sm transition hover:bg-white/40 cursor-pointer"
          >
            <IconChevronRight className="h-3.5 w-3.5" />
          </button>
        </div>

        <div className="pointer-events-none absolute bottom-3 right-4 z-10 rounded-full bg-black/25 px-2 py-[2px] text-[11px] font-medium tabular-nums text-white/90 backdrop-blur-sm">
          {current + 1} / {total}
        </div>
      </div>

      {/* 桌面端右侧公告卡片 */}
      <div className="hidden lg:flex lg:h-[268px] flex-col overflow-hidden rounded-[4px] bg-white">
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-[#e5e6eb] px-4 py-2.5">
          <span className="flex items-center gap-2 text-[15px] font-medium text-[#1d2129]">
            公告
            {announcements.length > 0 && (
              <span className="inline-flex h-5 items-center rounded-[2px] bg-[#f2f3f5] px-1.5 text-[12px] font-normal text-[#1d2129]">
                {announcements.length}
              </span>
            )}
          </span>
          {hasPopup && onOpenNotice && (
            <button
              type="button"
              aria-label="查看弹窗公告"
              title="查看弹窗公告"
              data-notice-anchor
              onClick={onOpenNotice}
              className="inline-flex h-6 w-6 items-center justify-center rounded-[2px] text-[#165dff] transition hover:bg-[#f2f3f5] cursor-pointer"
            >
              <IconNotification />
            </button>
          )}
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden p-3">
          <div className="flex flex-col gap-2.5">
            {announcements.length === 0 ? (
              <div className="text-[12px] text-[#86909c]">暂无公告</div>
            ) : (
              announcements.map((a) => (
                <div key={a.id} className="flex items-start gap-2 text-[12px]">
                  <span className="inline-flex h-5 shrink-0 items-center rounded-[2px] bg-[#e8f3ff] px-1.5 text-[11px] font-medium text-[#165dff]">
                    {new Date(a.createdAt).toLocaleDateString("zh-CN", { month: "2-digit", day: "2-digit" })}
                  </span>
                  <div className="min-w-0">
                    <div className="text-[#1d2129]">{a.title}</div>
                    {a.content && (
                      <div className="line-clamp-2 text-[11px] text-[#86909c]">
                        {contentToPlainText(a.content)}
                      </div>
                    )}
                  </div>
                </div>
              ))
            )}
          </div>
        </div>
      </div>
    </section>
  );
}
