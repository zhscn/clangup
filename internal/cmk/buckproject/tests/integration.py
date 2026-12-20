"""Run the Buck2 integration suite or select individual Project.test_* cases."""

import unittest

from cases.configuration import Configuration
from cases.dependencies import Dependencies
from cases.incremental import Incremental
from cases.instrumentation import Instrumentation
from cases.interop import Interop
from cases.linking import Linking
from cases.modules import Modules
from cases.outputs import Outputs
from workspace import Workspace


class Project(
    Outputs,
    Configuration,
    Dependencies,
    Incremental,
    Instrumentation,
    Interop,
    Linking,
    Modules,
    Workspace,
):
    """Each case builds an isolated consumer of the rule cell."""


if __name__ == "__main__":
    unittest.main(verbosity=2)
