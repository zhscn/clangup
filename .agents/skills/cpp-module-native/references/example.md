# 一个库，两个可以独立编译的实现

`wire` 解析固定长度的帧头。调用方只需 `import wire;`。两个算法共享帧头长度，但各自只依赖一份接口声明。这个例子特意保留两个分区来展示重建范围，小库可以把声明直接写进主接口。

## 接口

`wire/mod.cppm`

```cpp
export module wire;
export import :size;
export import :check;
```

`wire/size.cppm`

```cpp
export module wire:size;
export namespace wire {
unsigned payload_size(unsigned bytes);
}
```

`wire/check.cppm`

```cpp
export module wire:check;
export namespace wire {
bool has_header(unsigned bytes);
}
```

## 实现

`wire/detail/layout.cppm` 代替只给实现使用的内部头文件。两处实现都需要它，构建系统要为它提供 BMI。

```cpp
module wire:detail.layout;
namespace wire::detail {
constexpr unsigned header_bytes() { return 4; }
}
```

`wire/size.cc`

```cpp
module wire:size.impl;
import :size;
import :detail.layout;

namespace {
constexpr unsigned subtract_header(unsigned bytes) {
    constexpr auto header = wire::detail::header_bytes();
    return bytes < header ? 0 : bytes - header;
}
}

unsigned wire::payload_size(unsigned bytes) {
    return subtract_header(bytes);
}
```

`wire/check.cc`

```cpp
module wire:check.impl;
import :check;
import :detail.layout;

bool wire::has_header(unsigned bytes) {
    return bytes >= detail::header_bytes();
}
```

## 外部消费

`app/main.cc` 单独编译。它只导入主模块，同时使用两个分区的 API。返回值检查在 Release 中也生效。

```cpp
import wire;

int main() {
    if (wire::has_header(3) || !wire::has_header(4)) return 1;
    if (wire::payload_size(3) != 0 || wire::payload_size(7) != 3) return 2;
    return 0;
}
```

## 在现有构建系统里声明

下面两个片段使用同一组源码。沿用项目已经选择的构建方式。

### Buck2 与 rules_cppm

使用已配置 `rules_cppm` cell 的工程。将下面两个文件放在各自的包目录。实际项目按需要收窄目标可见性。

`wire/BUCK`

```python
load("@rules_cppm//:defs.bzl", "cxx_module")

cxx_module(
    name = "wire",
    srcs = glob(["**/*.cppm", "**/*.cc"]),
    visibility = ["//app:app"],
)
```

`app/BUCK`

```python
load("@rules_cppm//:defs.bzl", "cxx_module_binary")

cxx_module_binary(
    name = "app",
    srcs = ["main.cc"],
    deps = ["//wire:wire"],
)
```

`wire` 包只包含这个模块的源码，上面的 `glob()` 会递归匹配分区源码。若 `detail/` 本身是 Buck 包，检查包边界并调整源文件声明。用 `./buck2 run //app:app` 验证调用方，再用 `./buck2 build '//wire:wire[plan]' --show-output` 查看分区的导入和 BMI 生成决策。

要测试文件内的 `subtract_header`，使用带有 `buck/testing/` 的项目模板。在 `wire/BUCK` 中从 `//buck/testing:defs.bzl` 加载 `tested_cxx_module`，用它替换 `cxx_module`，保留目标名和可见性。然后在 `wire/size.cc` 末尾追加下列代码。

```cpp
#ifdef CPP_TEST
CPP_TEST_CASE("short input cannot underflow") {
    CPP_CHECK(subtract_header(3) == 0);
    CPP_CHECK(subtract_header(4) == 0);
    CPP_CHECK(subtract_header(7) == 3);
}
#endif
```

用 `./buck2 test //wire:wire -m tests` 确认有用例执行，再用 `./buck2 run //app:app -m release -m no_tests` 验证普通构建。

### CMake 与 Ninja

`CMakeLists.txt` 使用支持模块依赖扫描的编译器和生成器。两个文件集用不同的名称，类型都是 `CXX_MODULES`。

```cmake
cmake_minimum_required(VERSION 3.28)
project(wire_example LANGUAGES CXX)

add_library(wire STATIC)
target_compile_features(wire PUBLIC cxx_std_20)
target_sources(wire
  PUBLIC FILE_SET api TYPE CXX_MODULES BASE_DIRS wire
    FILES wire/mod.cppm wire/size.cppm wire/check.cppm
  PRIVATE FILE_SET impl TYPE CXX_MODULES BASE_DIRS wire
    FILES wire/size.cc wire/check.cc wire/detail/layout.cppm
)

add_executable(app app/main.cc)
target_link_libraries(app PRIVATE wire)
```

对于新目录，可用 `cmake -S . -B build -G Ninja`、`cmake --build build` 和 `./build/app`。已有项目优先用它的 preset 或构建命令。

如果项目已使用 cmk 的目录发现约定，在设置了 C++20 或更高标准并引入 `CmkModules.cmake` 后，可以用下列一行替代上述库的创建与源文件声明。保留独立的 `app` 目标和链接关系。

```cmake
cmk_module_library(wire STATIC ROOT wire)
```

## 验证依赖方向

在临时副本里分别做以下改动，逐次构建并恢复。观察实际编译动作，区分扫描、编译和重新链接。

- 只改 `size.cc` 中的函数体。通常只需重编这一个翻译单元，随后更新归档和可执行文件。
- 在 `:check` 中增加一个导出的常量。主接口和调用方可能重建，`:size.impl` 不应因隐式导入整个 `wire` 而重建。
- 修改 `:detail.layout` 的帧头长度。两个实现应看到新值。外部测试保留旧协议的期望时应失败。
- 在独立消费文件里尝试调用 `wire::detail::header_bytes()`。编译应失败。若项目明确要公开这个操作，另行设计接口。
