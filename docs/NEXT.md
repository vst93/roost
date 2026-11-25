# roost 下一轮任务

## 📥 插队区

当前为空。派发侧插队项优先；完成后在本文件历史留账。

## 下一项

**M290-V33：设置页 hub Test 完成后的键盘焦点与失败重试闭环（含 M289 验收缺口）。**

- [ ] 完成后的原生焦点：200/503 后 Test 必须能由可见的键盘焦点激活；查明 disabled→enabled 后原生焦点去向，交付可键盘到达、焦点明确的重试产品改动，不能仅改探针。验收为确定焦点后的 Tab/空格真窗口操作恰新增一次请求；`app/views/settings.asuka`、必要时 `app/icons/controls.asuka`、`scripts/smoke/desktop-settings-probe.py`。
- [ ] 失败后鼠标恢复：首次 503 真窗口可读状态码、Copy 实际取得修复命令；再按仅一次请求，200 显示新计数并清旧命令；等待连点仍仅一次。验收为窗口、隔离剪贴板与完整 HTTP 账本一致；`app/views/settings.asuka`、`scripts/smoke/desktop-settings-probe.py`。
- [ ] 失败后键盘恢复：明确焦点后空格启动重试，等待空格/Enter 不重入；完成显示新结果，endpoint 不变。验收为两次请求及焦点截图，不把按钮边框当作原生焦点证明；同上两文件。
- [ ] 黑白闭环一次矩阵：黑/白 × 首次 200/503 四例全部完成鼠标与键盘重试；额外 health 503 / sessions 502 可合并至六例。验收为等待像素变化 >0、恢复按钮、真实状态码/计数与 Copy/旧命令消失的窗口核读；`scripts/smoke/desktop-settings-probe.py`、`app/locales/en.json`、`app/locales/zh.json`（确有文案变化才改）。
- M289 父版为 `/tmp/roost-m289-v32/after/bundle/bin/roost`（构建退出 0，290.363 秒）。已有黑/200 的首次与鼠标重试通过：471px、等待各 1 请求、恢复 0px 差异、7→11 sessions；**完成后盲发 Enter 与 Space 均没有新请求，原因未定**。先确定原生焦点，再发激活键；不得第三次沿用盲发方案，不继续调 OCR。
- 一个场景，一个 ≤8 case 矩阵；Linux 构建用 `scripts/smoke/build-desktop.py --asuka /tmp/asuka-v0212/asuka --output <新目录>` 并保留会话至退出。功能先提交推送、探针独立提交；Go 门禁一次，smoke 最多三次，同类失败第二次停止。D0：隔离 roost 设置与 loopback，不启动 agent、不读库、不改用户 pane/agent 配置；不扩展 Hermes Test、字段、Save 或 P0/mac。

### 后续场景块（常驻队列）

**M291-V34：设置页 hub 草稿与测试结果的一致性。**

- [ ] 请求等待时地址/凭据不接受编辑，实际 endpoint 与窗口一致；验收为鼠标/Tab 编辑受阻、请求账本唯一；`app/views/settings.asuka`、`scripts/smoke/desktop-settings-probe.py`。
- [ ] 成功后修改地址立即清除旧成功结果；验收为新地址不显示旧计数、再次 Test 使用新地址；同上两文件。
- [ ] 失败后修改凭据清除旧错误与修复命令；验收为 Copy 入口与旧命令同时消失；同上两文件。
- [ ] 完成后两字段恢复鼠标/键盘编辑且不泄露凭据；验收为黑白主题成功/失败四例及脱敏请求账本；同上两文件。

**M292-V35：设置页 Hermes Test 等待与失败恢复。**

- [ ] Hermes Test 等待中鼠标连点仅一次请求；验收为等待反馈与独立 Hermes 请求账本；`app/views/settings.asuka`、`scripts/smoke/desktop-settings-probe.py`。
- [ ] 等待键盘激活不重入，完成后保留可见焦点；验收为原生焦点树与空格恢复恰新增一次；同上两文件、`app/icons/controls.asuka`。
- [ ] 成功/失败后可再测且显示新结果；验收为失败→成功计数更新、hub 状态不受影响；同上视图与探针。
- [ ] Hermes HTTP 失败保留真实状态码与中英文反馈；验收为黑白 × 成功/503 一次矩阵和 401/其他状态结构化记录；`app/views/settings.asuka`、`app/locales/en.json`、`app/locales/zh.json`、`scripts/smoke/desktop-settings-probe.py`。

## ✅ 历史

- ✅ P0：macOS 原生包 R1–R8 代码完成，等用户真机 Save；见 PLAN §10 M261–M269，真绿构建 `9a86b17`。账户计费阻塞不复查。
- ✅ V14：`asuka test app` 170/170 已收口，功能 `a509b30`，见 M271-V14 与 PLAN §10。
- ✅ V18：连接草稿原生重试闭环，`c5455d3` / `3cc09ad`，见 M275-V18。
- ✅ V19：功能 `da56bda`；原生验收由 M277 父版对照与 M278 修改版四例补齐，断言修复 `1c9b4b0`，见 M276-V19 / M277-V20 / M278-V21。
- ✅ M277-V20 的探针定位修复：`d95a824` / `9f433f4`；以独立文字裁片区分 Search 与 Clear search，父版深浅请求数均为 2，均复现回跳；修改版黑主题成功路径通过。报告 M277-V20。
- ✅ M277-V20 遗留由 M278-V21 收口：当轮第三次 smoke 停在 503 文案失配，修改版浅主题与 503 后清除当轮未验；本轮修正后补齐，保留历史失败记录。
- ✅ M278-V21：`1c9b4b0` 修正 1 条 503 文案断言并要求状态码；修改版黑/白 × 200/503 四例全部通过，Clear 标签均变化 177px、每例两个请求、等待受阻与完成后恢复均 PASS，`DESKTOP_SEARCH_CLEAR_AFTER=PASS`。Go build/vet/test 通过、数据库引用 0；报告 M278-V21。

- ✅ M279-V22：功能 `8c1ee2f`、探针 `12bed23`。父版深浅本地搜索均复现回跳、Clear 变化 0px；修改版黑/白 × 200/503 四例通过，Clear 均变化 177px、每例两个 `/api/sessions/search` 请求、等待受阻与完成后恢复均 PASS，503 清旧结果。父版/修改版 Linux 构建与 Go build/vet/test 通过，数据库引用 0；报告 M279-V22。

- ✅ M280-V23 功能与探针已交付：`15948a7` / `c98ddd0`，定位修正 `1c9cf50`。本地新建两字段复用 sending 禁用；父版/修改版 Linux 构建与 Go build/vet/test 通过、数据库引用 0。**视觉验收未收口**：两次均停在父版黑主题 Start OCR，创建请求 0，按同一失败第二次停止；不记等待保护或视觉 PASS。余项排入 M281-V24，见 M280-V23。

- ✅ M281-V24 的 Start/目录断言修复：`ac2143d` / `37b5640` / `3255a21`。父版黑/白均完成真窗口对照，等待可改写、两字段变化 0/0px、创建与首条消息各一次；Go build/vet/test 通过、数据库引用 0。**整体验收未收口**：第三次 smoke 修改版黑盲发编辑按键后误入 Settings；等待图两字段变化 422/578px、创建一次，完成/失败恢复未验。三次用尽停止，余项转 M282-V25，见 M281-V24。

- ✅ M282-V25 的焦点探针修复已交付：`cbe7149` / `953d6c3` / `c372428`，收尾修正空格激活按钮并保留失败步骤。黑主题鼠标编辑受阻、两字段变化 422/578px、创建一次；Go build/vet/test 通过、数据库引用 0。**四例验收未收口**：第三次 Tab 后旧编辑标记的空格激活 Search，三次用尽停止；无空格标记未实跑，余项转 M283-V26，见 M282-V25。

- ✅ M283-V26：`3bf04ab` / `95a7bff` 修复逐次 Tab 页面确认、失败状态行 OCR 并保存恢复读数；第二次 smoke 修改版黑/白 × 成功/失败四例全部通过，`DESKTOP_LOCAL_NEWCHAT_PENDING_AFTER=PASS`。两字段均变化 422/578px、Tab 两步跳过禁用字段、每例创建恰一次、搜索请求 0；成功首条消息一次并打开对应会话，失败无 prompt、保留草稿且恢复编辑。Go build/vet/test 通过、数据库引用 0；父版沿用 M281，M280–M282 的本地新建验收遗留至此收口。首次整侧栏 OCR 漏读红色错误文字的失败记录保留；报告 M283-V26。

- ✅ M284-V27 功能与父版对照已交付：`8b54b88`；探针 `feceb9e` / `dc1a7a6` / `291b818`。父版黑/白等待可改写、两字段 0/0px，实际消息与打开标题错位；修改版黑成功等待保护通过、变化 422/578px、Tab 四步跳过、创建一次且标题一致。黑失败等待保护已过，但第三次 smoke 停在 503 文案断言误期待 unreachable；恢复编辑及白主题未验，**整体验收未收口**，余项转 M285-V28。父版/修改版 Linux 构建及 Go build/vet/test 通过，数据库引用 0；见 M284-V27。

- ✅ M285-V28：`d45df5c` 修正 503 完整状态断言，`ea0f182` 消除白主题渐变对红色文字 OCR 的干扰。第二次 smoke 修改版黑/白 × 成功/失败四例全部通过，`DESKTOP_HUB_NEWCHAT_PENDING_AFTER=PASS`；两字段均变化 422/578px、Tab 四步跳过、每例创建一次、搜索请求 0，成功标题/目录/消息与请求一致，失败保留草稿并恢复编辑。Go build/vet/test 一次通过、数据库引用 0。父版沿用 M284，hub 两字段等待保护验收至此收口；首次白失败 OCR 漏后两行的证据保留。报告 M285-V28。

- ✅ M286-V29 功能与父版对照已交付：`3b32fb3`；探针 `ce1b8e8` / `3b6603a`。等待原生禁用与事件保护、请求 agent 快照；父版黑/白选择器变化 0px，鼠标/键盘可改选 other，POST fake 后错开 other transcript 均 404，每例创建恰一次。Go build/vet/test 一次通过、数据库引用 0。**修改版验收未收口**：Linux 构建两次在产物生成前终止，第一次 SIGTERM/143，第二次无完成状态；smoke 第一次父版通过后产物缺失，第二次预检退出，未运行第三次。余项转 M287-V30，见 M286-V29。

- ✅ M287-V30：构建入口 `96238fa`，焦点探针 `d3d905d` / `8dc4d07`；Linux release 退出 0、耗时 282.271 秒。第二次 smoke 黑/白 × 成功/503 四例全部通过，`DESKTOP_HUB_NEWCHAT_CHANNEL_AFTER=PASS`；选择器各变化 4304px、Tab 四步跳过禁用项、创建各一次，成功 POST fake 与 GET fake transcript 一致（200）且正文可见，503 保留通道/草稿并恢复切换。Go build/vet/test 一次通过、数据库引用 0，构建超时/中断/非零退出实验通过。M286 修改版验收至此收口；首轮焦点误导航失败记录保留，父版沿用 M286。见 M287-V30。

- ✅ M288-V31 功能与父版对照已交付：`63b2972` / `fd935a6`；探针 `1f65cba`。父版黑白等待 0px、鼠标 4 请求/键盘累计 7；修改版黑成功等待变化 471px、鼠标/键盘仅 1 请求，显示真实 7 sessions、按钮恢复并再按新增 1 请求。黑 503 等待保护同样通过，但第三次 smoke 因长句 OCR 误读 hub/is 退出，**整体验收未收口**：黑 503 恢复与白主题两例转 M289（必须含产品改动、不再调 OCR）。Linux 两版最终构建、Go build/vet/test 通过、数据库引用 0；首次语法编译及三次 smoke 证据均保留。见 M288-V31。

- ✅ M289-V32 的 HTTP 错误反馈代码已交付：功能 `5783906`；探针 `5e111db` / `e6206fe` / `e712db4`。503 中英提示增加状态码，health/list 其他 HTTP 失败独立显示；Linux build 退出 0、290.363 秒，Go build/vet/test 一次通过、数据库引用 0。黑/200 首次与鼠标重试均 471px、等待各 1 请求、恢复 0px、真窗口计数 7→11；两次 smoke 均停在键盘重试无新请求（Enter / Space），按同类失败第二次停止。**整体验收未收口**：503 恢复、键盘焦点、白主题及额外 HTTP 路径转 M290；未记完整矩阵 PASS。见 M289-V32。
