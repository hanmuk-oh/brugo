// No threads: the converters translate scripts in place.
exports.isMainThread = true;
exports.parentPort = null;
exports.workerData = null;
exports.Worker = function () {
  throw new Error('workers are not available');
};
