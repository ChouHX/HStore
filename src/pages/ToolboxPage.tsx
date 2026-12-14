"use client";

import {
  Alert,
  Button,
  Card,
  Checkbox,
  Input,
  Message,
  Select,
  Space,
  Table,
  Tag,
  Tabs,
} from "@arco-design/web-react";
import { IconCopy, IconDelete, IconDownload, IconRefresh } from "@arco-design/web-react/icon";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { StoreHeader } from "@/components/store/StoreHeader";
import { guessSecrets, totp, totpRemaining } from "@/lib/totp";
import { useSession } from "@/src/hooks/useSession";

/** 复制到剪贴板，兼容非 https 环境。 */
async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      document.body.removeChild(ta);
      return ok;
    } catch {
      return false;
    }
  }
}

/** 下载纯文本。 */
function downloadText(text: string, filename: string) {
  const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

// ===== 字段提取 =====

/**
 * 字段提取工具：按分隔符切分，勾选要保留的字段，批量重组输出。
 *
 * 卡密常见形态 `邮箱----密码----clientid----refreshtoken`，手工数分隔符
 * 容易出错。这里先自动解析出字段数并预览每段内容，再勾选需要的字段，
 * 原始文本与结果左右并排，边改边看。
 */
function FieldExtractTool({ initial }: { initial?: string }) {
  const [input, setInput] = useState(initial ?? "");
  const [sep, setSep] = useState("----");
  const [outSep, setOutSep] = useState("----");
  const [picked, setPicked] = useState<number[]>([1]);
  const [trim, setTrim] = useState(true);

  /** 有效数据行（去掉空行）。 */
  const lines = useMemo(() => input.split(/\r?\n/).filter((l) => l.trim() !== ""), [input]);

  /** 按分隔符切分后的二维数组。 */
  const matrix = useMemo(
    () => lines.map((l) => (sep === "" ? [l] : l.split(sep))),
    [lines, sep],
  );

  /** 字段数取所有行里的最大值，避免个别行缺字段导致漏选。 */
  const fieldCount = useMemo(
    () => matrix.reduce((max, parts) => Math.max(max, parts.length), 0),
    [matrix],
  );

  /** 每个字段的预览：取第一行的内容，方便识别哪一段是邮箱/密码。 */
  const previews = useMemo(() => {
    const first = matrix[0] ?? [];
    return Array.from({ length: fieldCount }, (_, i) => {
      const v = first[i] ?? "";
      const s = trim ? v.trim() : v;
      return s.length > 22 ? s.slice(0, 22) + "…" : s;
    });
  }, [matrix, fieldCount, trim]);

  // 分隔符变了以后，之前勾选的序号可能越界，收敛到有效范围
  useEffect(() => {
    setPicked((prev) => {
      const valid = prev.filter((i) => i >= 1 && i <= fieldCount);
      return valid.length > 0 ? valid : fieldCount > 0 ? [1] : [];
    });
  }, [fieldCount]);

  /** 按勾选顺序（序号升序）重组每一行。 */
  const result = useMemo(() => {
    if (picked.length === 0) return "";
    const cols = [...picked].sort((a, b) => a - b);
    return matrix
      .map((parts) =>
        cols
          .map((idx) => {
            const v = parts[idx - 1] ?? "";
            return trim ? v.trim() : v;
          })
          .join(outSep),
      )
      .join("\n");
  }, [matrix, picked, outSep, trim]);

  const resultCount = useMemo(() => result.split("\n").filter(Boolean).length, [result]);

  return (
    <div className="flex flex-col gap-3">
      <Alert
        type="info"
        content="粘贴卡密或任意结构化文本，自动解析字段后勾选需要的内容。支持一次处理多行。"
      />

      <div className="grid gap-3 sm:grid-cols-4">
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">原分隔符</div>
          <Input value={sep} onChange={setSep} placeholder="---- 或 , 或 |" autoComplete="off" />
        </div>
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">输出分隔符</div>
          <Input
            value={outSep}
            onChange={setOutSep}
            placeholder="拼接选中字段用"
            autoComplete="off"
          />
        </div>
        <div className="sm:col-span-2">
          <div className="mb-1 text-[12px] text-[#4e5969]">选项</div>
          <Space size={8} wrap>
            <Checkbox checked={trim} onChange={setTrim}>
              去首尾空格
            </Checkbox>
            <span className="text-[12px] text-[#86909c]">
              共 {lines.length} 行 / {fieldCount} 个字段
            </span>
          </Space>
        </div>
      </div>

      {fieldCount > 0 && (
        <div>
          <div className="mb-1 flex flex-wrap items-center gap-2 text-[12px] text-[#4e5969]">
            <span>勾选要提取的字段（可多选）</span>
            <Button size="mini" onClick={() => setPicked(Array.from({ length: fieldCount }, (_, i) => i + 1))}>
              全选
            </Button>
            <Button size="mini" onClick={() => setPicked([])}>
              清空
            </Button>
          </div>
          <div className="flex flex-wrap gap-2">
            {Array.from({ length: fieldCount }, (_, i) => i + 1).map((idx) => (
              <label
                key={idx}
                className={`flex cursor-pointer items-center gap-1.5 rounded border px-2 py-1 text-[12px] ${
                  picked.includes(idx)
                    ? "border-[#165dff] bg-[#e8f3ff] text-[#165dff]"
                    : "border-[#e5e6eb] text-[#4e5969]"
                }`}
              >
                <Checkbox
                  checked={picked.includes(idx)}
                  onChange={(c) =>
                    setPicked((prev) =>
                      c ? [...prev, idx].sort((a, b) => a - b) : prev.filter((x) => x !== idx),
                    )
                  }
                />
                <span>第 {idx} 段</span>
                {previews[idx - 1] && (
                  <span className="max-w-[160px] truncate text-[#86909c]">{previews[idx - 1]}</span>
                )}
              </label>
            ))}
          </div>
        </div>
      )}

      {/* 原始文本与结果左右并排，边改边看 */}
      <div className="grid gap-3 lg:grid-cols-2">
        <div className="flex flex-col">
          <div className="mb-1 flex items-center justify-between">
            <span className="text-[12px] text-[#4e5969]">原始文本</span>
            <Button size="mini" icon={<IconDelete />} onClick={() => setInput("")}>
              清空
            </Button>
          </div>
          <Input.TextArea
            value={input}
            onChange={setInput}
            placeholder={"每行一条，例如：\nuser1@outlook.com----pass1----cid1----token1\nuser2@outlook.com----pass2----cid2----token2"}
            autoSize={{ minRows: 10, maxRows: 20 }}
            style={{
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
              fontSize: 12,
            }}
          />
        </div>

        <div className="flex flex-col">
          <div className="mb-1 flex flex-wrap items-center gap-2">
            <span className="text-[12px] text-[#4e5969]">
              提取结果（{resultCount} 条）
            </span>
            <Button
              size="mini"
              icon={<IconCopy />}
              disabled={!result}
              onClick={() =>
                void copyText(result).then((ok) =>
                  ok ? Message.success(`已复制 ${resultCount} 条`) : Message.error("复制失败"),
                )
              }
            >
              复制
            </Button>
            <Button
              size="mini"
              icon={<IconDownload />}
              disabled={!result}
              onClick={() => downloadText(result, `extract-${picked.join("-") || "empty"}.txt`)}
            >
              下载
            </Button>
          </div>
          <Input.TextArea
            readOnly
            value={result}
            autoSize={{ minRows: 10, maxRows: 20 }}
            placeholder="勾选字段后，结果会实时显示在这里"
            style={{
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
              fontSize: 12,
            }}
          />
        </div>
      </div>
    </div>
  );
}

// ===== 2FA =====

interface TotpRow {
  secret: string;
  code: string;
  error?: string;
}

/**
 * 2FA 工具：用 Base32 secret 生成 TOTP 验证码。
 *
 * 计算全在浏览器完成（Web Crypto），secret 不会发到服务器。
 */
function TotpTool({ initial }: { initial?: string }) {
  const [input, setInput] = useState(initial ?? "");
  const [digits, setDigits] = useState(6);
  const [period, setPeriod] = useState(30);
  const [rows, setRows] = useState<TotpRow[]>([]);
  const [remaining, setRemaining] = useState(totpRemaining());
  const timer = useRef<ReturnType<typeof setInterval> | null>(null);

  const secrets = useMemo(() => {
    const list = input
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
    // 一行里如果粘了整段卡密，尝试自动识别 secret
    return list.map((line) => {
      if (/^[A-Z2-7\s-]{16,64}$/i.test(line)) return line.replace(/[\s-]/g, "");
      const guesses = guessSecrets(line);
      return guesses[0] ?? line;
    });
  }, [input]);

  const refresh = useCallback(async () => {
    const next: TotpRow[] = [];
    for (const secret of secrets) {
      try {
        const code = await totp(secret, { digits, period });
        next.push({ secret, code });
      } catch (e) {
        next.push({ secret, code: "", error: (e as Error).message });
      }
    }
    setRows(next);
  }, [secrets, digits, period]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  // 每秒刷新倒计时，跨周期自动换码
  useEffect(() => {
    if (timer.current) clearInterval(timer.current);
    timer.current = setInterval(() => {
      const left = totpRemaining(period);
      setRemaining(left);
      if (left === period) void refresh();
    }, 1000);
    return () => {
      if (timer.current) clearInterval(timer.current);
    };
  }, [period, refresh]);

  return (
    <div className="flex flex-col gap-3">
      <Alert
        type="info"
        content="验证码全部在本地浏览器计算，secret 不会上传到服务器。支持直接粘贴整段卡密自动识别。"
      />

      <div className="grid gap-3 sm:grid-cols-3">
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">位数</div>
          <Select value={digits} onChange={(v) => setDigits(Number(v))} style={{ width: "100%" }}>
            <Select.Option value={6}>6 位（默认）</Select.Option>
            <Select.Option value={8}>8 位</Select.Option>
          </Select>
        </div>
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">周期（秒）</div>
          <Select value={period} onChange={(v) => setPeriod(Number(v))} style={{ width: "100%" }}>
            <Select.Option value={30}>30 秒（默认）</Select.Option>
            <Select.Option value={60}>60 秒</Select.Option>
          </Select>
        </div>
        <div className="flex items-end">
          <div className="text-[12px] text-[#86909c]">
            当前周期剩余 <b className="text-[#165dff]">{remaining}</b> 秒
          </div>
        </div>
      </div>

      <div className="grid gap-3 lg:grid-cols-2">
        <div className="flex flex-col">
          <div className="mb-1 flex items-center justify-between">
            <span className="text-[12px] text-[#4e5969]">
              2FA secret（每行一个，或直接粘整段卡密）
            </span>
            <Space size={8}>
              <Button size="mini" icon={<IconRefresh />} onClick={() => void refresh()}>
                刷新
              </Button>
              <Button size="mini" icon={<IconDelete />} onClick={() => setInput("")}>
                清空
              </Button>
            </Space>
          </div>
          <Input.TextArea
            value={input}
            onChange={setInput}
            placeholder={"例如：JBSWY3DPEHPK3PXP\n或整段卡密：user@outlook.com----pass----cid----token----JBSWY3DPEHPK3PXP"}
            autoSize={{ minRows: 10, maxRows: 20 }}
            style={{
              fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
              fontSize: 12,
            }}
          />
        </div>

        <div className="flex flex-col">
          <div className="mb-1 text-[12px] text-[#4e5969]">验证码（{rows.length} 条）</div>
          <Table
            rowKey={(r) => r.secret}
            size="small"
            data={rows}
            pagination={false}
            scroll={{ x: 400, y: 320 }}
            noDataElement={
              <div className="py-6 text-center text-[12px] text-[#86909c]">
                粘贴 secret 后自动生成验证码
              </div>
            }
            columns={[
              {
                title: "Secret",
                dataIndex: "secret",
                render: (v: string) => (
                  <span className="font-mono text-[11px] text-[#4e5969]">{v}</span>
                ),
              },
              {
                title: "验证码",
                dataIndex: "code",
                width: 140,
                render: (v: string, r: TotpRow) =>
                  r.error ? (
                    <Tag size="small" color="red">
                      {r.error}
                    </Tag>
                  ) : (
                    <span className="font-mono text-[15px] font-semibold tracking-wider text-[#165dff]">
                      {v}
                    </span>
                  ),
              },
              {
                title: "",
                dataIndex: "op",
                width: 70,
                render: (_: unknown, r: TotpRow) => (
                  <Button
                    size="mini"
                    icon={<IconCopy />}
                    disabled={!r.code}
                    onClick={() =>
                      void copyText(r.code).then((ok) =>
                        ok ? Message.success("已复制") : Message.error("复制失败"),
                      )
                    }
                  />
                ),
              },
            ]}
          />
        </div>
      </div>
    </div>
  );
}

/**
 * 工具箱页面：通用工具，未登录也可使用。
 *
 * 支持从订单详情页带卡密跳进来（?cards=...），两个工具都会预填。
 */
export function ToolboxPage() {
  const user = useSession();
  const [search] = useSearchParams();
  const cards = search.get("cards") ?? "";
  const [tab, setTab] = useState("extract");

  return (
    <div className="min-h-screen bg-[#f7f8fa]">
      <StoreHeader user={user ?? null} announcements={[]} active="toolbox" />
      <main className="mx-auto flex w-full max-w-[1200px] flex-col gap-4 px-4 py-5">
        <Card bordered={false}>
          <div className="mb-3 text-[15px] font-medium text-[#1d2129]">工具箱</div>
          {cards ? (
            <div className="mb-3">
              <Alert
                type="success"
                content={`已从订单带入 ${cards.split("\n").filter(Boolean).length} 条卡密，可直接提取字段或算 2FA。`}
              />
            </div>
          ) : null}
          <Tabs activeTab={tab} onChange={setTab} type="rounded">
            <Tabs.TabPane key="extract" title="字段提取">
              <FieldExtractTool initial={cards} />
            </Tabs.TabPane>
            <Tabs.TabPane key="totp" title="2FA 验证码">
              <TotpTool initial={cards} />
            </Tabs.TabPane>
          </Tabs>
        </Card>
      </main>
    </div>
  );
}
