# 通过 Chat Completions 调用翻译服务

1. 在分组管理中选择 **Google Translate** 或 **DeepL** 新建分组。它们是独立平台，不需要创建 OpenAI 分组或安装插件。
2. 在管理员侧栏的 **翻译管理** 中点击「添加账号」，选择同一平台并绑定分组（也可绑定复合分组）。已创建的翻译账号会直接显示在这里，不再出现在 AI 账号管理中。Google 使用非官方免密接口，可能被限流或停用。DeepL 选择与自有 API Key 对应的 Free 或 Pro 接口；编辑时密钥留空表示保留。
3. 为每个模型名填写一个上游支持的目标语言代码，例如 Google 的 `google-zh → zh-CN`、DeepL 的 `deepl-en → EN-US`。同一分组的多个账号如使用同名模型，应保持目标语言一致。
4. 用该分组的 **Sub2API API Key** 请求 `GET /v1/models` 查看可用模型。以下示例使用 Google 分组：

```sh
curl "$SUB2API_URL/v1/chat/completions" \
  -H "Authorization: Bearer $SUB2API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"google-zh","messages":[{"role":"user","content":"Good morning!"}]}'
```

只把最后一条 `user` 消息的文本发给翻译服务，原文不需要加“请翻译”等指令。支持字符串，或由字符串、`type: text`、`type: input_text` 文本块组成的数组。源语言自动检测，目标语言由账号设置决定。开启 `stream: true` 时等待上游完成后，一次性发送译文增量，再发送停止事件和 `[DONE]`；可用 `stream_options.include_usage` 请求用量帧。

在 **翻译管理 → 添加或编辑账号** 中设置「每次最多翻译的原文字符数」（`credentials.translation_max_chars`）。Google 和 DeepL 均可填写 1–5000 的整数，未配置的旧账号默认 5000。文本块按顺序拼接后，只发送前 N 个 Unicode 码点，超出部分不翻译、不计入用量和费用。测试连接使用相同的上限。如需完整翻译长文，请在客户端分段发送。

若返回 HTTP 400，请检查最后一条 `user` 消息：截断后不能为空或全为空白，整条消息不能混入图片等非文本内容。不会自动改用系统提示词或较早的消息。错误响应不包含原文。

## 站内计费

默认每百万原文字符 Google 20 美元、DeepL 25 美元。分组模型定价优先于渠道模型定价，两者都未覆盖时使用平台默认价；仍应用原有倍率。可用具体模型名或 `*` 覆盖输入单价。按字符计费时，原文的空格、标点、换行均计入，1 个 Unicode 码点记为 1 个输入单位，译文计 0 个输出单位。例如倍率为 1 时，Google 翻译 1000 个字符默认扣 0.02 美元。

DeepL Free 和 Pro 仅使用不同的上游接口，站内默认单价相同。若希望 Free 账号的用户免费使用，可将这些账号放在单独的 DeepL 分组，在分组模型定价中为 `*` 设置输入单价 0。若同一分组混用 Free 和 Pro 账号，价格按模型匹配，不会按账号套餐区分。

这些是站内计价规则，不代表上游实际账单；不自动折算免费额度、订阅月费或阶梯折扣。
