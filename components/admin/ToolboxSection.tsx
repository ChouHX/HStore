"use client";

import {
  Alert,
  Button,
  Card,
  Input,
  InputNumber,
  Message,
  Select,
  Space,
  Table,
  Tag,
  Tabs,
} from "@arco-design/web-react";
import { IconCopy, IconDelete, IconRefresh } from "@arco-design/web-react/icon";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { guessSecrets, totp, totpRemaining } from "@/lib/totp";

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

// ===== 字段提取 =====

/**
 * 字段提取工具：把一段结构化文本按分隔符切开，取指定位置的字段。
 *
 * 卡密常见形态是 `邮箱----密码----clientid----refreshtoken`，
 * 手工数分隔符容易出错，这里做成可视化配置 + 批量处理。
 */
function FieldExtractTool({ initial }: { initial?: string }) {
  const [input, setInput] = useState(initial ?? "");
  const [sep, setSep] = useState("----");
  const [index, setIndex] = useState(1);
  const [skipEmpty, setSkipEmpty] = useState(true);
  const [trim, setTrim] = useState(true);

  const rows = useMemo(() => {
    const lines = input.split(/\r?\n/);
    const out: { line: number; raw: string; value: string; ok: boolean }[] = [];
    lines.forEach((raw, i) => {
      if (!raw.trim()) return;
      const parts = sep === "" ? [raw] : raw.split(sep);
      const picked = parts[index - 1];
      const value = picked === undefined ? "" : trim ? picked.trim() : picked;
      const ok = value !== "" || !skipEmpty;
      out.push({ line: i + 1, raw, value, ok });
    });
    return out;
  }, [input, sep, index, skipEmpty, trim]);

  const extracted = useMemo(
    () => rows.filter((r) => r.ok && r.value !== "").map((r) => r.value),
    [rows],
  );

  const fieldCount = useMemo(() => {
    const first = input.split(/\r?\n/).find((l) => l.trim());
    if (!first) return 0;
    return sep === "" ? 1 : first.split(sep).length;
  }, [input, sep]);

  return (
    <div className="flex flex-col gap-3">
      <Alert
        type="info"
        content="把卡密或任意结构化文本粘进来，按分隔符切分后取指定字段。支持一次处理多行。"
      />

      <div className="grid gap-3 sm:grid-cols-3">
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">分隔符</div>
          <Input
            value={sep}
            onChange={setSep}
            placeholder="例如 ---- 或 , 或 |"
            autoComplete="off"
          />
        </div>
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">
            提取第几个字段
            {fieldCount > 0 && (
              <span className="ml-1 text-[#86909c]">（当前文本共 {fieldCount} 段）</span>
            )}
          </div>
          <InputNumber
            value={index}
            min={1}
            max={99}
            precision={0}
            style={{ width: "100%" }}
            onChange={(v) => setIndex(Number(v) || 1)}
          />
        </div>
        <div>
          <div className="mb-1 text-[12px] text-[#4e5969]">选项</div>
          <Space size={8} wrap>
            <Tag
              checkable
              checked={trim}
              onCheck={() => setTrim((v) => !v)}
              style={{ cursor: "pointer" }}
            >
              去首尾空格
            </Tag>
            <Tag
              checkable
              checked={skipEmpty}
              onCheck={() => setSkipEmpty((v) => !v)}
              style={{ cursor: "pointer" }}
            >
              跳过空值
            </Tag>
          </Space>
        </div>
      </div>

      <div>
        <div className="mb-1 flex items-center justify-between">
          <span className="text-[12px] text-[#4e5969]">原始文本</span>
          <Button size="mini" icon={<IconDelete />} onClick={() => setInput("")}>
            清空
          </Button>
        </div>
        <Input.TextArea
          value={input}
          onChange={setInput}
          placeholder={"每行一条，例如：\nuser1@outlook.com----pass1----clientid1----token1\nuser2@outlook.com----pass2----clientid2----token2"}
          autoSize={{ minRows: 6, maxRows: 14 }}
          style={{ fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace", fontSize: 12 }}
        />
      </div>

      <div>
        <div className="mb-1 flex flex-wrap items-center gap-2">
          <span className="text-[12px] text-[#4e5969]">
            提取结果（{extracted.length} 条）
          </span>
          <Button
            size="mini"
            icon={<IconCopy />}
            disabled={extracted.length === 0}
            onClick={() =>
              void copyText(extracted.join("\n")).then((ok) =>
                ok ? Message.success(`已复制 ${extracted.length} 条`) : Message.error("复制失败"),
              )
            }
          >
            复制全部
          </Button>
          <Button
            size="mini"
            disabled={extracted.length === 0}
            onClick={() => {
              const blob = new Blob([extracted.join("\n")], { type: "text/plain;charset=utf-8" });
              const url = URL.createObjectURL(blob);
              const a = document.createElement("a");
              a.href = url;
              a.download = `extract-field-${index}.txt`;
              a.click();
              URL.revokeObjectURL(url);
            }}
          >
            下载 TXT
          </Button>
        </div>
        <Input.TextArea
          readOnly
          value={extracted.join("\n")}
          autoSize={{ minRows: 5, maxRows: 14 }}
          placeholder="结果会显示在这里"
          style={{ fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace", fontSize: 12 }}
        />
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
        <div className="sm:col-span-1">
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

      <div>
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
          autoSize={{ minRows: 5, maxRows: 12 }}
          style={{ fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace", fontSize: 12 }}
        />
      </div>

      <Table
        rowKey={(r) => r.secret}
        size="small"
        data={rows}
        pagination={false}
        scroll={{ x: 520 }}
        noDataElement={
          <div className="py-4 text-center text-[12px] text-[#86909c]">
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
            width: 150,
            render: (v: string, r: TotpRow) =>
              r.error ? (
                <Tag size="small" color="red">
                  {r.error}
                </Tag>
              ) : (
                <span className="font-mono text-[16px] font-semibold tracking-wider text-[#165dff]">
                  {v}
                </span>
              ),
          },
          {
            title: "操作",
            dataIndex: "op",
            width: 90,
            render: (_: unknown, r: TotpRow) => (
              <Button
                size="mini"
                icon={<IconCopy />}
                disabled={!r.code}
                onClick={() =>
                  void copyText(r.code).then((ok) =>
                    ok ? Message.success("已复制验证码") : Message.error("复制失败"),
                  )
                }
              >
                复制
              </Button>
            ),
          },
        ]}
      />
    </div>
  );
}

/**
 * 管理员工具箱：日常处理卡密时用的小工具集合。
 *
 * 支持从订单详情页带卡密跳进来（?cards=...），两个工具都会预填，
 * 省去手工复制粘贴。
 */
export function ToolboxSection() {
  const [search] = useSearchParams();
  const cards = search.get("cards") ?? "";
  const [tab, setTab] = useState("extract");

  return (
    <div className="flex flex-col gap-4">
      <Card bordered={false} title="工具箱">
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
    </div>
  );
}
