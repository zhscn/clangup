# 把模块关系映射到构建系统

判断一个文件的角色时，先看预处理后生效的模块声明。全局模块片段的 `module;`、私有模块片段的 `module :private;` 和分区声明 `module M:P;` 含义不同。不要通过文件后缀或搜索第一个 `module` 字样来决定归类。

## Buck2 和 rules_cppm

先确认工作区中的 [rules_cppm](https://github.com/zhscn/rules_cppm) 版本及工具链。用 `cmk new demo --buck2` 创建采用 Clang 的独立工程，加 `--gcc` 选择 GCC 16。项目模板由 cmk 维护，创建后用 Buck2 构建。

- 每个 `cxx_module` 声明一个主模块及其分区和实现，目标名与模块名不同时设置 `module`。用 `srcs` 声明源文件，私有头文件放进 `headers`。导入模块的应用使用 `cxx_module_binary`。
- 当前目标使用的依赖放入 `deps`，允许消费者直接导入的模块放入 `exported_deps`。用普通 `cxx_library` 发布文本头文件及其宏。Buck2 的 `visibility` 决定谁可以依赖该目标。
- Clang 按扫描结果决定是否为实现分区生成 BMI，GCC 为每个分区生成 CMI。用 `[plan]` 查看 `reason`、`imports` 和 `indirect`，用 `[compilation-database]` 对照实际命令。比较编译参数时保留同一源文件的不同配置。
- 在可信工作区中用 cmk 做源码级检查和反向依赖分析。将标签替换成项目实际目标。

```sh
cmk modules check //wire:wire
cmk modules check //wire/... -m release
cmk impact //app:app
```

cmk 内置的模块检查器读取所选配置的源码和依赖。指定目标时，该目标必须提供 `ModuleCompilationInfo`。使用包或子树模式时，cmk 会筛选提供模块信息的目标。

## CMake 和 cmk

对启用命名模块扫描的 CMake 项目，按扫描器报告的模块提供者组织源文件。参考 [CMake 的模块构建说明](https://cmake.org/cmake/help/latest/manual/cmake-cxxmodules.7.html)和[文件集定义](https://cmake.org/cmake/help/latest/command/target_sources.html#file-sets)。

| 声明 | 典型的库目标归类 |
| --- | --- |
| `export module M;` 与 `export module M:P;` | 对外提供库接口时放入 `PUBLIC FILE_SET ... TYPE CXX_MODULES` |
| `module M:P;` | 放入 `PRIVATE FILE_SET ... TYPE CXX_MODULES`，包括没有导入者的 `.cc` 实现分区 |
| `module M;` | 普通源文件，确保启用模块扫描 |
| 只有 `import M;` 的消费者 | 普通源文件，确保启用模块扫描，并链接提供模块的目标 |

程序内部的模块可以使用私有文件集。公开文件集的接口不能依赖只随私有文件集提供的分区。检查导出、安装及消费侧重建 BMI 时是否仍能获得所有必需的接口。CMake 的文件集可见性与 C++ 中的 `export` 分别决定构建输入和语言可见性。

使用 [cmk 的 CmkModules.cmake](https://github.com/zhscn/clangup/blob/main/docs/cxx-modules.md) 时，先看项目实际使用的 helper。默认的库布局将 `ROOT` 下常规 `.cppm` 作为公开接口，将 `detail/` 下的 `.cppm` 和实现源文件作为私有模块提供者。普通 `main.cc`、仅含 `import` 的测试和 `module M;` 放到发现根目录之外，用普通目标源文件显式添加。可用 `cmk modules check` 核对布局。

是否为无人导入的分区写出 BMI，取决于 CMake 和编译器组合。即使构建工具能省去 BMI，仍要保留扫描、对象文件和链接输入。

## 既有 API 与编译诊断

- 旧头文件必须继续工作时，先区分“转出头文件已有声明”和“把声明移入命名模块”。前者可在全局模块片段包含原头文件，在模块声明后用 `export using` 选择需要公开的名字。核对重载、模板、运算符、宏和头文件配置。后者适合允许调整 ABI 并可重建消费方的库。参考 [Clang 的模块迁移说明](https://clang.llvm.org/docs/StandardCPlusPlusModules.html)。
- 出现找不到模块时，先查源文件是否进入所选配置、所属目标、扫描得到的完整名字和允许直接导入的边。出现同名 BMI 冲突时，沿静态库、动态库及 CMake 依赖分别追溯同一生产者，检查是否把普通与 PIC 变体带进同一翻译单元。
- 编译通过却链接失败时，检查模块接口及分区的对象文件是否进入链接、静态库是否被正确提取，以及共享库是否导出所需符号。BMI 供编译器读取，无法替代对象文件。避免用重复编译同一份实现的方式补符号。
- 增量构建异常时，对照变更前后的扫描依赖和编译命令，检查是否存在隐式主接口依赖、全局编译选项变化、生成头文件漏报或宏改变导入关系。保留原构建目录用于对比，在独立目录验证干净构建。
