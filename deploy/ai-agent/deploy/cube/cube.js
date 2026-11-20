'use strict';

// Mounted alongside runtime.js at /cube/conf. Legacy datasource routing and
// authentication are fail-closed; see README.md for the migration boundaries.
module.exports = require('./runtime').createRuntime();
