# 03.11 知识库与个人 Wiki

v1.0 · 目标设计 · 阶段 3：原文找回；阶段 5、6：整理与更新 · [总目录](../README.md) · [统一收件箱](07-inbox.md) · [个人上下文理解](09-context.md) · [经历与个人时间线](10-timeline.md) · [长期记忆与认知更新](12-memory.md)

## 让一页知识能回答追问

小林搜「通知拉取」，先看到原方案和自己画过线的段落，再看到个人 Wiki 上的「适用条件」。旧文要求读主库，新文讨论只读副本，页面并列说明各自的版本和前提。点一句话能回到当时引用的原文。若小林问「我为什么选它」，页面链接到时间线里的那句原话，作者观点与个人选择分开显示。

收件箱里点「存入知识库」才选择目标库，也可预先给特定来源设置规则。只有临时阅读权的资料按许可提供引用。个人批注默认留在私人空间，发给团队前单独检查披露范围。一次收藏不会自动成为个人偏好。

## 沿用文档和页面两条路径

`internal/router/routes_knowledge.go` 注册文档写入、Wiki 页面编辑和版本恢复。`internal/application/service/knowledge_post_process.go` 在启用 Wiki 时记录待处理操作，`internal/router/task.go` 将入库和收尾任务交给 `WikiIngest.Handle`。`internal/application/service/wiki_ingest_cite.go` 可把引用关联到分块。个人场景还需从页面段落追到采集版本，并在撤权时找到受影响的段落。

一份文档可以有多次修订，每版分块保留原文定位。一个页面汇集多份文档，每条观点标注来源版本、引用范围、适用条件及支持或反驳关系。本人批注与生成段落分开维护；重建索引沿用文档和页面编号。原件已更新但新页未生成时，旧页显示引用日期与待更新提示。

```mermaid
flowchart LR
    A[入库意向] --> C[目标库与来源权限]
    B[已处理资料] --> C
    C --> D[文档修订与分块]
    D --> E[原文检索]
    D --> F[观点与出处关系]
    F --> G[页面草稿与差异]
    H[本人批注] --> G
    G --> I[可见页面与反向链接]
    F --> J[撤回影响清单]
```

## 入库和更新何时可见

提案 `POST /api/v1/inbox/:id/file-to-kb` 记录目标库和所选采集版本。该意向与 `context.processed` 谁先到都可，二者齐备才执行。按目标库、采集编号和版本去重，重复提交返回原任务。原文可搜与页面可读分别标记；未开启 Wiki 的库在原文可搜后结束。

```mermaid
sequenceDiagram
    actor U as 本人
    participant I as 收件箱
    participant P as 上下文处理
    participant K as 知识服务
    participant W as Wiki 任务
    U->>I: 选定私人库
    I->>K: 记录入库意向
    P-->>K: context.processed
    K->>K: 核对来源、版本和目标库写权限
    K->>K: 写文档并建立分块索引
    K-->>I: 原文可搜
    opt 已开启 Wiki
        K->>W: 提交待整理的文档版本
        W->>K: 读取获准分块和当前页版本
        alt 页面被本人修改
            W-->>U: 展示差异并保留原页
            U->>W: 选择采用的段落
        else 版本一致
            W->>W: 核对引用和适用条件
        end
        W->>K: 复查权限并按版本发布
        K-->>U: knowledge.updated，展示来源
    end
    P-->>K: context.withdrawn
    K->>K: 停用受影响引用并排队重算
    K-->>U: 返回仍有效的内容
```

## 引用失效时

收到 `capture.withdrawn` 或结论撤回时，先过滤受影响的检索结果、旧页面和缓存，再清理分块及派生引用。有其他依据的段落重新核对，无依据的停止展示。生成失败只重试对应页面，原文仍可按权限查找。现有 `viewer` 可预览原文，阶段 10 的仅问答授权还需限制预览、下载和引用长度。

参考 [MediaWiki](https://www.mediawiki.org/wiki/Help:Page_history) 的页面历史与差异查看。先打通私人入库和原文定位，再做多来源页面、编辑冲突和撤回。用两份相反的资料建页，逐句打开出处；撤回一份后旧链接也不得泄露，重建后本人批注仍在。待定：哪些页面更新允许免确认发布。
