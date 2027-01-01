[English](../../en/guides/remote-compilation.md) | 简体中文

# 远程编译

如果单个包就会耗尽 runner 的内存，可以交给资源更充足的执行器编译。其余包和最终链接仍在本机完成。

```mermaid
sequenceDiagram
    participant R as Runner
    participant E as 远程执行器
    R->>E: 查询缺少的输入
    E-->>R: 返回所需文件列表
    R->>E: 补齐输入，提交编译
    E->>E: 编译选中的包
    E-->>R: 下载编译结果
    R->>R: 继续构建并链接
```

只有执行器缺少的输入才需要上传。启用远程缓存后，执行器还可以从服务端缓存取得已有依赖。

## 哪些包会发往远端

Go 命中缓存时会跳过编译。需要编译时，`gobuildd toolexec` 按导入路径匹配规则。执行器用与客户端匹配的工具链处理选中的包。工具链缺失或网络故障可能触发本地重试，源码编译错误会直接返回给 Go。

如果只有多个包同时编译才超出内存，可以先[限制本地并行编译](serial-packages.md)，省去传输成本。

[将指定包交给远程编译](offload-package.md) · [部署远程编译服务](../deployment/executor.md) · [查询执行接口](../reference/http-api.md)
