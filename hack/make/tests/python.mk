PYTHON_TESTS_DIR := hack/tests
RELEASE_SCRIPTS_TESTS_DIR := .github/scripts/release/fbc

## Runs the unit tests of the python scripts used by CI (hack/tests/test_*.py) and by the release (release-config scripts)
test/python: prerequisites/python
	$(PYTHON) -m unittest discover --verbose --start-directory $(PYTHON_TESTS_DIR) --pattern 'test_*.py'
	$(PYTHON) -m unittest discover --verbose --start-directory $(RELEASE_SCRIPTS_TESTS_DIR) --pattern 'test_*.py'
