// opencode V2 插件:default 导出 { id, setup }。不 import @opencode/plugin,
// 避免本仓库(无根 package.json)为一个 hook 引入 node 依赖;Plugin.define 仅是同形状的透传。
import { matchContent, extractFromPatch } from "../../tools/arch-guard/match.mjs";

type ToolEvent = { tool: string; input?: Record<string, any> };

export default {
  id: "zerx.arch-guard",
  async setup(ctx: any) {
    const cwd = ctx.location.directory as string;
    await ctx.tool.hook("execute.before", (event: ToolEvent) => {
      const tool = event.tool;
      const args = event.input ?? {};
      let items: { filePath: string; content: string }[] = [];
      if (tool === "write" || tool === "edit") {
        const filePath = args.filePath ?? args.path;
        const content = args.content ?? args.newString ?? args.new_string ?? "";
        if (filePath) items = [{ filePath, content }];
      } else if (tool === "apply_patch") {
        items = extractFromPatch(args.patchText ?? args.patch ?? args.input ?? "");
      } else {
        return;
      }
      const hits = items.flatMap((it) =>
        matchContent({ toolName: tool, filePath: it.filePath, content: it.content, cwd }),
      );
      if (hits.length) {
        throw new Error("[arch-guard]\n" + hits.map((h: any) => `${h.name}: ${h.message}`).join("\n"));
      }
    });
  },
};
