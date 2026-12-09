PYTHON_TESTS_DIR := hack/tests

## Runs the unit tests (hack/tests/test_*.py) of the python scripts used by CI
test/python: prerequisites/python
	$(PYTHON) -m unittest discover --start-directory $(PYTHON_TESTS_DIR) --pattern 'test_*.py'
