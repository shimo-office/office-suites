# 五期阶段产物

按最新 Roadmap，将五期需求对应到五个累计源码快照和五个 Release。使用完整现有功能时选择**最新版本 v0.9.45**（见[后续版本](#后续版本)）；表中五个阶段版本用于追溯历史交付。

| 阶段 | 主要范围 | 保留版本与产物 | 原始来源提交 | 资产数 |
|---|---|---|---|---|
| 一期 · 基础版 | 文件与目录、Go 程序、Windows、初始化与登录 | [v0.9.1](https://github.com/shimo-office/office-suites/releases/tag/v0.9.1) | `2d97d8d` | 8 |
| 二期 · 通用编辑 | 通用编辑器、轻文档、电子表格及页面核验 | [v0.9.13](https://github.com/shimo-office/office-suites/releases/tag/v0.9.13) | `ce09fc3` | 8 |
| 三期 · 高级套件 | 文稿、幻灯片、应用表格、表单及分发完善 | [v0.9.27](https://github.com/shimo-office/office-suites/releases/tag/v0.9.27) | `a40ee02` | 11 |
| 四期 · 石墨 Office 接入 | 会话导入、切号、退出、续期、宿主浏览器及前期修复 | [v0.9.42](https://github.com/shimo-office/office-suites/releases/tag/v0.9.42) | `2d8cffc` | 11 |
| 五期 · 管理与集成 | 39 项文件、模板、审计、上传、导出与版本管理 | [v0.9.44](https://github.com/shimo-office/office-suites/releases/tag/v0.9.44) | `7888caa` | 11 |

这些版本是历史累计快照：早期版本的具体支持范围以当时的命令和验收记录为准，后续补强随累积版本提供。v0.9.3 的历史 Release 没有资产，因此一期选择实际有交付程序的 v0.9.1。

## 后续版本

五期之后的常规版本在五期基础上累积，按版本号发布，不再归入新的阶段。

| 版本 | 主要范围 | 版本与产物 | 来源提交 | 资产数 |
|---|---|---|---|---|
| 后续 · 表格公式与修复 | 表格公式手册、重新登录判定、加密调试端点及产品命名 | [v0.9.45](https://github.com/shimo-office/office-suites/releases/tag/v0.9.45) | `d151d09` | 11 |

## 下载与更新

各 Release 页面按系统和架构提供原生程序、bootstrap.sh 和 SKILL.md。三至五期另包含 npm、SkillHub 和 WorkBuddy 包。程序与技能请选择同一个版本；旧包的原始内容和版本号保持不变。

```bash
shimo-net update
# npm 安装也可使用
npm install -g shimo-net-cli@latest
```

已安装技能需另行更新。[安装说明](install.md)和[npm 指南](npm.md)提供平台及固定版本用法。

## 阶段命名与来源

最新 Roadmap 的四期专指[石墨 Office](https://shimo.net/products/office-desktop)（原 Office Harness）会话接入，五期指 v0.9.43–v0.9.44 完成的 39 项能力。旧提交、旧技能和历史测试报告中，这组 39 项能力曾称为“四期”；本次统一阶段目录和 Release 说明为“五期”，原始版本包保留其历史字节与标签。

GitHub 主线以五个提交呈现累计阶段；Gitee 镜像保持相同的五个阶段，首页链接本地化合并到最后一个镜像提交。原有版本标签保留原始来源，因而历史标签仍可查看整理前的代码；这与主线的五个提交分开计算。已有克隆可能因主线历史变化提示分叉，备份本地改动后重新克隆或重新对齐新主线。

整理时只保留表中的五个阶段 Release，此后的常规版本照常新增 Release。其它中间 Release 的说明、资产与摘要先存入维护者的外部备份再清理；对应固定版本下载直链会失效。历史 npm 版本保持原状；当前安装与更新入口使用最新版本。完整逐版本说明见[整理前版本流水](internal/release-history-legacy.md)。

整理属于源码与交付记录归档，应用源码保持 v0.9.44 的发布实现，原始标签和保留资产不移动、不覆盖；历史版本不重跑发布以替换同版本程序。
